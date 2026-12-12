package httpapi

import (
	"sync"
	"time"

	"github.com/Miku0139oao/tos-auto/internal/db"
)

// sgt 是每日配額的日界時區（Asia/Singapore，UTC+8，無日光節約）。
var sgt = time.FixedZone("SGT", 8*3600)

// Usage 追蹤每日 MCP 呼叫配額與活動日誌：記憶體計數即時判斷，DB 寫入走單執行緒背景佇列。
type Usage struct {
	db   *db.DB
	now  func() time.Time
	logf func(string, ...any)

	mu    sync.Mutex
	day   string
	users map[int64]int64
	ips   map[string]int64

	closeOnce sync.Once
	ch        chan usageOp
	stop      chan struct{}
	done      chan struct{}
}

type usageOp struct {
	kind   string // user | ip | log | sync
	userID int64
	ipHash string
	day    string
	log    *db.UserLog
	ack    chan struct{}
}

func newUsage(d *db.DB, now func() time.Time, logf func(string, ...any)) *Usage {
	u := &Usage{
		db: d, now: now, logf: logf,
		users: map[int64]int64{}, ips: map[string]int64{},
		ch:   make(chan usageOp, 2048),
		stop: make(chan struct{}),
		done: make(chan struct{}),
	}
	go u.loop()
	return u
}

// Close 停止背景寫入器（盡量把佇列剩餘的計數與日誌寫完）；可重複呼叫。
func (u *Usage) Close() {
	u.closeOnce.Do(func() {
		close(u.stop)
		<-u.done
	})
}

func (u *Usage) loop() {
	defer close(u.done)
	for {
		select {
		case <-u.stop:
			for {
				select {
				case op := <-u.ch:
					u.write(op)
				default:
					return
				}
			}
		case op := <-u.ch:
			u.write(op)
		}
	}
}

func (u *Usage) write(op usageOp) {
	var err error
	switch op.kind {
	case "user":
		err = u.db.BumpUsageDaily(op.userID, op.day)
	case "ip":
		err = u.db.BumpUsageIPDaily(op.ipHash, op.day)
	case "log":
		if op.log != nil {
			err = u.db.AddUserLog(*op.log)
		}
	case "sync":
		if op.ack != nil {
			close(op.ack)
		}
		return
	}
	if err != nil && u.logf != nil {
		u.logf("usage 寫入失敗：%v", err)
	}
}

func (u *Usage) dayKey() string {
	return u.now().In(sgt).Format("2006-01-02")
}

// ensureDayLocked 在跨日時清空記憶體計數（DB 仍保留歷史）。
func (u *Usage) ensureDayLocked() {
	d := u.dayKey()
	if u.day != d {
		u.day = d
		u.users = map[int64]int64{}
		u.ips = map[string]int64{}
	}
}

// Allow 檢查並累計當日配額（per-user 與 per-IP）。任一超限即拒絕且不累計。
// limit<=0 表示該維度不限。
func (u *Usage) Allow(userID, userLimit int64, ipHash string, ipLimit int64) bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.ensureDayLocked()

	// 無論目前是否有限制，都以 DB 當日累計初始化記憶體計數：-1（無限制）
	// 當天若被改回正數配額，計數仍從真實用量起算，而不是從重啟後的 0 起算。
	if _, ok := u.users[userID]; !ok {
		if n, err := u.db.UsageDailyCount(userID, u.day); err == nil {
			u.users[userID] = n
		}
	}
	if userLimit > 0 && u.users[userID] >= userLimit {
		return false
	}
	if ipLimit > 0 {
		if _, ok := u.ips[ipHash]; !ok {
			if n, err := u.db.UsageIPCount(ipHash, u.day); err == nil {
				u.ips[ipHash] = n
			}
		}
		if u.ips[ipHash] >= ipLimit {
			return false
		}
	}
	u.users[userID]++
	u.ips[ipHash]++
	day := u.day
	select {
	case u.ch <- usageOp{kind: "user", userID: userID, day: day}:
	default: // 佇列滿載時丟棄 DB 寫入；記憶體計數仍正確
	}
	select {
	case u.ch <- usageOp{kind: "ip", ipHash: ipHash, day: day}:
	default:
	}
	return true
}

// RecordLog 非同步送出使用者活動或 MCP 呼叫日誌。
func (u *Usage) RecordLog(entry db.UserLog) {
	if entry.UserID <= 0 {
		return
	}
	if entry.TS == "" {
		entry.TS = u.now().UTC().Format(time.RFC3339)
	}
	select {
	case <-u.stop:
		_ = u.db.AddUserLog(entry)
	default:
		select {
		case u.ch <- usageOp{kind: "log", log: &entry}:
		default:
		}
	}
}

// Flush 等待先前已排隊的計數與日誌都寫入資料庫（最多等 500ms）。
func (u *Usage) Flush() {
	ack := make(chan struct{})
	select {
	case <-u.stop:
		return
	case u.ch <- usageOp{kind: "sync", ack: ack}:
	default:
		return
	}
	select {
	case <-ack:
	case <-u.done:
	case <-time.After(500 * time.Millisecond):
	}
}

// TodayCount 回傳該使用者今日（Asia/Singapore）累計 MCP 呼叫次數。
func (u *Usage) TodayCount(userID int64) int64 {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.ensureDayLocked()
	if n, ok := u.users[userID]; ok {
		return n
	}
	n, err := u.db.UsageDailyCount(userID, u.day)
	if err == nil {
		u.users[userID] = n
	}
	return n
}

// ResetToday 是管理員「重置今日用量」的唯一入口：先 Flush 讓佇列中已計數的
// BumpUsageDaily 落盤（否則 DELETE 之後才寫回，重置會被還原、was 也少報），
// 再在鎖內刪除 DB 當日列並清掉記憶體計數——配額強制只讀記憶體，少了這一步
// 被擋下的使用者重置後仍會 429。下一次 Allow/TodayCount 會從 DB（0）重新種入。
// 回傳重置前落盤的呼叫數（稽核用）。
func (u *Usage) ResetToday(userID int64) (int64, error) {
	u.Flush()
	u.mu.Lock()
	defer u.mu.Unlock()
	u.ensureDayLocked()
	was, err := u.db.ResetUsageToday(userID, u.day)
	if err != nil {
		return 0, err
	}
	delete(u.users, userID)
	return was, nil
}
