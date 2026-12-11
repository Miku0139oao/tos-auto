package httpapi

import (
	"sync"
	"time"

	"github.com/Miku0139oao/tos-auto/internal/db"
)

// sgt 是每日配額的日界時區（Asia/Singapore，UTC+8，無日光節約）。
var sgt = time.FixedZone("SGT", 8*3600)

// Usage 追蹤每日 MCP 呼叫配額：記憶體計數即時判斷，DB 寫入走背景佇列（best-effort）。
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
	kind   string // user | ip
	userID int64
	ipHash string
	day    string
}

func newUsage(d *db.DB, now func() time.Time, logf func(string, ...any)) *Usage {
	u := &Usage{
		db: d, now: now, logf: logf,
		users: map[int64]int64{}, ips: map[string]int64{},
		ch:   make(chan usageOp, 1024),
		stop: make(chan struct{}),
		done: make(chan struct{}),
	}
	go u.loop()
	return u
}

// Close 停止背景寫入器（盡量把佇列剩餘的計數寫完）；可重複呼叫。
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

	if userLimit > 0 {
		if _, ok := u.users[userID]; !ok {
			if n, err := u.db.UsageDailyCount(userID, u.day); err == nil {
				u.users[userID] = n
			}
		}
		if u.users[userID] >= userLimit {
			return false
		}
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
