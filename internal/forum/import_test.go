package forum

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/Miku0139oao/tos-auto/internal/db"
)

// fakeBahamut 以 httptest 模擬手機版列表與文章頁。
func fakeBahamut(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasPrefix(r.URL.Path, "/ajax/MB_B_2k14.php"):
			q := r.URL.Query()
			switch {
			case q.Get("keyword") != "":
				fmt.Fprint(w, listPage(201, "【心得】轉珠技巧總整理 ・綜合討論"))
			case q.Get("page") == "1":
				fmt.Fprint(w, listPage(104, "【攻略】龍刻入門 ・攻略心得"))
			default:
				fmt.Fprint(w, listPage(101, "【討論】新手術語問答 ・綜合討論")+
					listPage(102, "【密技】關卡抗性整理 ・綜合討論")+
					listPage(103, "【閒聊】這期合作 ・綜合討論")+
					"<!--PARA-->bsn=23805&subbsn=0&ltype=&page=1")
			}
		case strings.HasPrefix(r.URL.Path, "/forum/C.php"):
			id, _ := strconv.ParseInt(r.URL.Query().Get("snA"), 10, 64)
			fmt.Fprint(w, articlePage(id, "測試文章 "+strconv.FormatInt(id, 10), "內文提到轉珠與排珠技巧。"))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

// listPage 產生一筆列表項目的 HTML。
func listPage(id int64, inner string) string {
	title, sub := inner, "綜合討論"
	if i := strings.Index(inner, "・"); i >= 0 {
		title, sub = inner[:i], inner[i+len("・"):]
	}
	return fmt.Sprintf(`<li><a id="snA_%d" href="C.php?bsn=23805&snA=%d&bpage=1&ltype=">
<p class="blist1">攻略<span class="blist-good">5</span></p>
<div><h4>%s</h4>
<p class="blist2"><span>12-10 12:00・%s</span>
<span><i class="fa fa-commenting"></i>3</span></p></div></a></li>`, id, id, title, sub)
}

// articlePage 產生一篇文章頁的 HTML（含一則回覆）。
func articlePage(id int64, title, body string) string {
	return fmt.Sprintf(`<html><head><title>%s @神魔之塔 哈啦板 - 巴哈姆特</title></head><body>
<div class="cbox_man"><a href="home.php?owner=tester">tester</a>
<span>2026-12-10 12:34:56</span>
<span class="tool-num gp-count" id="gp_%d">3</span></div>
<article class="cbox_txt" id="cf%d">%s<br>重點第二行</article>
<article class="cbox_txt" id="cf_reply">回覆不納入</article>
</body></html>`, title, id, id, body)
}

func TestCrawlStoresThreads(t *testing.T) {
	srv := fakeBahamut(t)
	d, err := db.Open(filepath.Join(t.TempDir(), "forum.db"))
	if err != nil {
		t.Fatalf("開啟測試資料庫: %v", err)
	}
	defer d.Close()

	im := &Importer{DB: d, Client: &Client{HTTP: srv.Client(), Base: srv.URL, MinInterval: 0}}
	ctx := context.Background()
	sum, err := im.Crawl(ctx, Options{
		Keywords:           []string{"轉珠"},
		MaxPagesPerKeyword: 2,
		LatestPages:        1,
		MaxThreads:         10,
	})
	if err != nil {
		t.Fatalf("Crawl: %v", err)
	}
	// 最新 1 頁 3 篇 + 關鍵字 1 篇（201），共 4 篇。
	if sum.ListingRefs != 4 || sum.Stored != 4 || sum.Failed != 0 {
		t.Fatalf("summary = %+v", sum)
	}
	th, err := d.GetForumThread(101)
	if err != nil {
		t.Fatalf("GetForumThread: %v", err)
	}
	if th.Title != "測試文章 101" || th.Type != "攻略" || th.SubBoard != "綜合討論" || th.GP != 5 || th.Replies != 3 {
		t.Fatalf("討論串欄位不符：%+v", th)
	}
	if th.Author != "tester" || th.PostedAt != "2026-12-10 12:34:56" {
		t.Fatalf("作者／時間不符：%+v", th)
	}
	if !strings.Contains(th.Body, "轉珠與排珠技巧") || strings.Contains(th.Body, "回覆不納入") {
		t.Fatalf("內文不符：%q", th.Body)
	}
	// 全文檢索（FTS、CJK bigram）應能找到含「排珠」的串。
	hits, err := d.SearchForum("排珠", "", 5)
	if err != nil {
		t.Fatalf("SearchForum: %v", err)
	}
	if len(hits) != 4 {
		t.Fatalf("SearchForum(排珠) hits = %d，預期 4", len(hits))
	}
	// 關鍵字命中的串（201）也應入庫。
	if _, err := d.GetForumThread(201); err != nil {
		t.Fatalf("關鍵字結果未入庫：%v", err)
	}

	// 再跑一次（不 refresh）：全部跳過既有。
	sum2, err := im.Crawl(ctx, Options{
		Keywords:           []string{"轉珠"},
		MaxPagesPerKeyword: 2,
		LatestPages:        1,
		MaxThreads:         10,
	})
	if err != nil {
		t.Fatalf("第二次 Crawl: %v", err)
	}
	if sum2.Stored != 0 || sum2.Skipped != 4 {
		t.Fatalf("第二次 summary = %+v", sum2)
	}

	// refresh：重抓既有。
	sum3, err := im.Crawl(ctx, Options{
		LatestPages: 1,
		MaxThreads:  3,
		Refresh:     true,
	})
	if err != nil {
		t.Fatalf("第三次 Crawl: %v", err)
	}
	if sum3.Stored != 3 || sum3.Skipped != 0 {
		t.Fatalf("第三次 summary = %+v", sum3)
	}
}

func TestCrawlRecordsPerThreadErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/ajax/") {
			fmt.Fprint(w, listPage(301, "【討論】壞掉的串 ・綜合討論"))
			return
		}
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	defer srv.Close()
	d, err := db.Open(filepath.Join(t.TempDir(), "forum.db"))
	if err != nil {
		t.Fatalf("開啟測試資料庫: %v", err)
	}
	defer d.Close()
	im := &Importer{DB: d, Client: &Client{HTTP: srv.Client(), Base: srv.URL, MinInterval: 0}}
	sum, err := im.Crawl(context.Background(), Options{LatestPages: 1, MaxThreads: 5})
	if err != nil {
		t.Fatalf("單串失敗不應中斷整批: %v", err)
	}
	if sum.Failed == 0 || len(sum.Errors) == 0 {
		t.Fatalf("應記錄失敗：%+v", sum)
	}
}

func TestImportOne(t *testing.T) {
	srv := fakeBahamut(t)
	d, err := db.Open(filepath.Join(t.TempDir(), "forum.db"))
	if err != nil {
		t.Fatalf("開啟測試資料庫: %v", err)
	}
	defer d.Close()
	im := &Importer{DB: d, Client: &Client{HTTP: srv.Client(), Base: srv.URL, MinInterval: 0}}
	th, err := im.ImportOne(context.Background(), 555)
	if err != nil {
		t.Fatalf("ImportOne: %v", err)
	}
	if th.ThreadID != 555 || th.Title != "測試文章 555" {
		t.Fatalf("匯入結果不符：%+v", th)
	}
	if !strings.Contains(th.Body, "排珠") {
		t.Fatalf("內文 = %q", th.Body)
	}
}
