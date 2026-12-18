package forum

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Miku0139oao/tos-auto/internal/db"
)

// hotListPage 產生看板列表的一筆項目（可指定回覆數）。
func hotListPage(id int64, title string, replies int) string {
	return fmt.Sprintf(`<li><a id="snA_%d" href="C.php?bsn=23805&snA=%d&bpage=1&ltype=">
<p class="blist1">討論<span class="blist-good">2</span></p>
<div><h4>%s</h4>
<p class="blist2"><span>12-14 22:04・綜合討論</span>
<span><i class="fa fa-commenting"></i>%d</span></p></div></a></li>`, id, id, title, replies)
}

// hotThreadHTML 產生一篇彙整串的某一頁：第一頁含標題、頁碼選單與第一樓，
// 其餘頁只有回文（每樓內文帶卡片編號，模擬通關隊長彙整）。
func hotThreadHTML(page, totalPages int, floors ...int) string {
	var b strings.Builder
	if page <= 1 {
		b.WriteString(`<html><head><title>【討論】#1『測試關』夢魘級 通關隊長彙整 @神魔之塔 哈啦板 - 巴哈姆特</title></head><body><select>`)
		for p := 1; p <= totalPages; p++ {
			fmt.Fprintf(&b, `<option value="%d">%d 頁 / %d 頁</option>`, p, p, totalPages)
		}
		b.WriteString(`</select>`)
		b.WriteString(`<div class="cbox_man "><a href="/home/home.php?owner=op">op</a><span>2026-12-13 23:50:43</span><span class="cbox_man-floor">#1</span></div>`)
		b.WriteString(`<article class="cbox_txt" id="cf1">彙整串第一樓。</article>`)
	} else {
		b.WriteString(`<html><body>`)
	}
	for _, f := range floors {
		fmt.Fprintf(&b, `<div class="cbox_man "><a href="/home/home.php?owner=u%d">u%d</a><span>2026-12-14 22:04:01</span><span class="cbox_man-floor">#%d</span></div>`+
			`<article class="cbox_txt" id="cf%d">11201/62/1 排行 #%d</article>`, f, f, f, f, f)
	}
	b.WriteString(`</body></html>`)
	return b.String()
}

// SinceFloor 增量模式只補抓「已收錄最高樓的下一樓所在頁」到最末頁，不重掃中間頁，
// 且不得宣稱完整（否則 Upsert 會把沒抓到的中間樓層當成已刪除修剪掉）。
func TestFetchThreadSinceFloorSkipsMiddlePages(t *testing.T) {
	var requested []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		page := r.URL.Query().Get("page")
		if page == "" {
			page = "1"
		}
		requested = append(requested, page)
		switch page {
		case "1":
			fmt.Fprint(w, hotThreadHTML(1, 3, 2))
		case "2":
			fmt.Fprint(w, hotThreadHTML(2, 3, 21))
		default:
			fmt.Fprint(w, hotThreadHTML(3, 3, 41, 42))
		}
	}))
	defer srv.Close()
	c := &Client{HTTP: srv.Client(), Base: srv.URL, MinInterval: 0}
	// 已收錄到第 40 樓：第 41 樓在第 3 頁 → 只抓第 1 頁（第一樓／總頁數）與第 3 頁。
	th, err := c.FetchThread(context.Background(), 732464, ThreadOptions{SinceFloor: 40})
	if err != nil {
		t.Fatalf("FetchThread: %v", err)
	}
	if strings.Join(requested, ",") != "1,3" {
		t.Fatalf("請求頁碼 = %v，預期只抓 1、3（略過第 2 頁）", requested)
	}
	if th.TotalPages != 3 || th.Complete {
		t.Fatalf("TotalPages = %d、Complete = %v，預期 3／false（增量不完整）", th.TotalPages, th.Complete)
	}
	if len(th.Replies) != 3 || th.Replies[0].Floor != 2 || th.Replies[1].Floor != 41 || th.Replies[2].Floor != 42 {
		t.Fatalf("回文 = %+v", th.Replies)
	}
}

// 已收錄樓層已經覆蓋到最末頁（下一樓超過最末頁）時，仍重抓最末頁以拿到頁尾新回文；
// 不足 3 頁的討論串被夾回第 2 頁後等於整串都抓到了，此時仍可標記為完整。
func TestFetchThreadSinceFloorClampsToLastPage(t *testing.T) {
	var requested []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		page := r.URL.Query().Get("page")
		if page == "" {
			page = "1"
		}
		requested = append(requested, page)
		if page == "1" {
			fmt.Fprint(w, hotThreadHTML(1, 2, 2))
			return
		}
		fmt.Fprint(w, hotThreadHTML(2, 2, 21, 22))
	}))
	defer srv.Close()
	c := &Client{HTTP: srv.Client(), Base: srv.URL, MinInterval: 0}
	// 已收錄到第 40 樓（最末頁尾端）；總頁數只有 2 → 重抓第 2 頁即拿到新樓層。
	th, err := c.FetchThread(context.Background(), 732464, ThreadOptions{SinceFloor: 40})
	if err != nil {
		t.Fatalf("FetchThread: %v", err)
	}
	if strings.Join(requested, ",") != "1,2" {
		t.Fatalf("請求頁碼 = %v，預期 1、2（重抓最末頁）", requested)
	}
	if !th.Complete {
		t.Fatal("開始頁被夾回第 2 頁時第 1、2 頁都已抓到，Complete 應為 true")
	}
	if len(th.Replies) != 3 || th.Replies[2].Floor != 22 {
		t.Fatalf("回文 = %+v", th.Replies)
	}
}

// 3 頁的討論串已收錄到第 60 樓（已到最末頁）→ 下一樓已超過最末頁，仍重抓最末頁
// （頁尾可能再長回文）；不重掃第 2 頁、也不得宣稱完整（中間頁沒重抓）。
func TestFetchThreadSinceFloorRereadsLastPage(t *testing.T) {
	var requested []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		page := r.URL.Query().Get("page")
		if page == "" {
			page = "1"
		}
		requested = append(requested, page)
		switch page {
		case "1":
			fmt.Fprint(w, hotThreadHTML(1, 3, 2))
		case "3":
			fmt.Fprint(w, hotThreadHTML(3, 3, 41, 42))
		default:
			fmt.Fprint(w, hotThreadHTML(2, 3, 21))
		}
	}))
	defer srv.Close()
	c := &Client{HTTP: srv.Client(), Base: srv.URL, MinInterval: 0}
	th, err := c.FetchThread(context.Background(), 732464, ThreadOptions{SinceFloor: 60})
	if err != nil {
		t.Fatalf("FetchThread: %v", err)
	}
	if strings.Join(requested, ",") != "1,3" || th.Complete || len(th.Replies) != 3 || th.Replies[2].Floor != 42 {
		t.Fatalf("請求 %v、Complete %v、回文 %+v", requested, th.Complete, th.Replies)
	}
}

// 從第 2 頁一路抓到最末頁（已收錄僅到第 20 樓）時仍屬完整抓取。
func TestFetchThreadSinceFloorFullWhenStartingAtSecondPage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		page := r.URL.Query().Get("page")
		if page == "" {
			fmt.Fprint(w, hotThreadHTML(1, 2, 2))
			return
		}
		fmt.Fprint(w, hotThreadHTML(2, 2, 21))
	}))
	defer srv.Close()
	c := &Client{HTTP: srv.Client(), Base: srv.URL, MinInterval: 0}
	th, err := c.FetchThread(context.Background(), 732464, ThreadOptions{SinceFloor: 20})
	if err != nil {
		t.Fatalf("FetchThread: %v", err)
	}
	if !th.Complete || len(th.Replies) != 2 {
		t.Fatalf("Complete = %v、回文 %d 則，預期 true／2", th.Complete, len(th.Replies))
	}
}

// RefreshHot：列表中的彙整串未收錄 → 整串收錄；已收錄且回覆數增加 → 增量補抓；
// 回覆數未變的彙整串不送任何文章頁請求；非彙整串完全略過。
func TestRefreshHotRefreshesOnlyChangedThreads(t *testing.T) {
	var articleHits int32
	replies900 := 2
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasPrefix(r.URL.Path, "/ajax/MB_B_2k14.php"):
			fmt.Fprint(w,
				hotListPage(900, "【討論】#1『測試關』夢魘級 通關隊長彙整", replies900)+
					hotListPage(901, "【攻略】普通攻略", 5)+
					hotListPage(902, "【討論】#2『新關』地獄級 通關隊長彙整", 1))
		case strings.HasPrefix(r.URL.Path, "/forum/C.php"):
			atomic.AddInt32(&articleHits, 1)
			switch r.URL.Query().Get("snA") {
			case "900":
				if r.URL.Query().Get("page") == "2" {
					if replies900 >= 3 {
						fmt.Fprint(w, hotThreadHTML(2, 2, 21, 22))
					} else {
						fmt.Fprint(w, hotThreadHTML(2, 2, 21))
					}
					return
				}
				fmt.Fprint(w, hotThreadHTML(1, 2, 2))
			case "902":
				fmt.Fprint(w, hotThreadHTML(1, 1, 2))
			default:
				http.NotFound(w, r)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	d, err := db.Open(filepath.Join(t.TempDir(), "forum.db"))
	if err != nil {
		t.Fatalf("開啟測試資料庫: %v", err)
	}
	defer d.Close()
	// 900 已收錄但回文還沒抓到（12/14 04:30 完整刷新時回文還是 0 的情境）。
	if err := d.UpsertForumThread(&db.ForumThread{ThreadID: 900, Title: "舊標題", Replies: 0}); err != nil {
		t.Fatalf("預置討論串: %v", err)
	}
	im := &Importer{DB: d, Client: &Client{HTTP: srv.Client(), Base: srv.URL, MinInterval: 0}}

	sum, err := im.RefreshHot(context.Background(), HotOptions{LatestPages: 1})
	if err != nil {
		t.Fatalf("RefreshHot: %v", err)
	}
	if sum.ListingRefs != 3 || sum.Candidates != 2 || sum.Refreshed != 2 || sum.NewThreads != 1 || sum.NewReplies != 3 || sum.Skipped != 0 || sum.Failed != 0 {
		t.Fatalf("第一次 summary = %+v", sum)
	}
	th900, err := d.GetForumThread(900)
	if err != nil {
		t.Fatalf("GetForumThread(900): %v", err)
	}
	if th900.Replies != 2 || !strings.Contains(th900.Title, "通關隊長彙整") {
		t.Fatalf("900 應更新標題與回覆數：%+v", th900)
	}
	if n, _ := d.ForumReplyCount(900); n != 2 {
		t.Fatalf("900 回文數 = %d，預期 2", n)
	}
	if mf, _ := d.ForumReplyMaxFloor(900); mf != 21 {
		t.Fatalf("900 最高樓層 = %d，預期 21", mf)
	}
	if th902, err := d.GetForumThread(902); err != nil || th902.Replies != 1 {
		t.Fatalf("902 應新收錄：%+v, %v", th902, err)
	}
	if exists, _ := d.ForumThreadExists(901); exists {
		t.Fatal("非彙整串 901 不應收錄")
	}

	// 第二次：列表回覆數沒變 → 全部略過，不再送任何文章頁請求。
	hitsBefore := atomic.LoadInt32(&articleHits)
	sum2, err := im.RefreshHot(context.Background(), HotOptions{LatestPages: 1})
	if err != nil {
		t.Fatalf("第二次 RefreshHot: %v", err)
	}
	if sum2.Skipped != 2 || sum2.Refreshed != 0 {
		t.Fatalf("第二次 summary = %+v，預期全部略過", sum2)
	}
	if got := atomic.LoadInt32(&articleHits); got != hitsBefore {
		t.Fatalf("無變化的趟次仍抓了文章頁：%d → %d", hitsBefore, got)
	}

	// 第三次：900 多了一則回文（列表 2 → 3）→ 只補抓尾端，新增 1 則。
	replies900 = 3
	sum3, err := im.RefreshHot(context.Background(), HotOptions{LatestPages: 1})
	if err != nil {
		t.Fatalf("第三次 RefreshHot: %v", err)
	}
	if sum3.Refreshed != 1 || sum3.NewReplies != 1 || sum3.Skipped != 1 {
		t.Fatalf("第三次 summary = %+v", sum3)
	}
	if n, _ := d.ForumReplyCount(900); n != 3 {
		t.Fatalf("第三次後 900 回文數 = %d，預期 3", n)
	}
	if th, _ := d.GetForumThread(900); th.Replies != 3 {
		t.Fatalf("第三次後 900 回覆數 = %d，預期 3", th.Replies)
	}
	if v, ok, _ := d.GetMeta("forum_last_crawl_at"); !ok || v == "" {
		t.Fatal("刷新後應更新 meta.forum_last_crawl_at")
	}
}
