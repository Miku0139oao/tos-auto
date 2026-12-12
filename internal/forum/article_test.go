package forum

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// 手機版文章頁樣本：第一樓 + 一則回覆，驗證只取第一樓且 HTML 轉純文字正確。
const articleFixture = `<html><head>
<title>【攻略】新手入坑指南（轉珠／組隊／資源分配） @神魔之塔 哈啦板 - 巴哈姆特</title>
</head><body>
<div class="cbox_man">
<a href="home.php?owner=kh567v">作者</a>
<span class="cbox_man-floor">#1</span>
<span>2026-12-06 18:26:50</span>
<span class="tool-num gp-count" id="gp_4251282">42</span>
</div>
<article class="cbox_txt" id="cf4251282">
<p>前言：這篇整理<strong>轉珠</strong>與<b>組隊</b>的基本觀念。</p>
第一行<br>第二行&nbsp;有空格
<img src="a.png"><img src="b.png">
<div>段落二 &amp; 重點：<a href="https://example.com">攻略連結</a></div>
<blockquote>引用內容</blockquote>
</article>
<article class="cbox_txt" id="cf4251403">這是第二樓的回覆，不應納入。</article>
</body></html>`

func TestParseArticle(t *testing.T) {
	a, err := ParseArticle(732370, articleFixture)
	if err != nil {
		t.Fatalf("ParseArticle: %v", err)
	}
	if a.ID != 732370 {
		t.Fatalf("ID = %d", a.ID)
	}
	if a.Title != "【攻略】新手入坑指南（轉珠／組隊／資源分配）" {
		t.Fatalf("Title = %q", a.Title)
	}
	if a.Author != "kh567v" || a.PostedAt != "2026-12-06 18:26:50" || a.GP != 42 {
		t.Fatalf("作者／時間／GP = %q / %q / %d", a.Author, a.PostedAt, a.GP)
	}
	if strings.Contains(a.Body, "第二樓") {
		t.Fatalf("不應納入回覆內容：%q", a.Body)
	}
	for _, want := range []string{"前言：這篇整理轉珠與組隊的基本觀念。", "第一行", "第二行 有空格", "[圖片]", "段落二 & 重點：攻略連結", "引用內容"} {
		if !strings.Contains(a.Body, want) {
			t.Fatalf("內文缺少 %q：\n%s", want, a.Body)
		}
	}
	if a.Images != 2 {
		t.Fatalf("Images = %d，預期 2", a.Images)
	}
	if strings.Contains(a.Body, "[圖片][圖片]") {
		t.Fatalf("連續圖片應壓縮：%q", a.Body)
	}
	if strings.Contains(a.Body, "<") {
		t.Fatalf("內文殘留標籤：%q", a.Body)
	}
}

// 手機版實際版面的 GP 在文章之後的互動區：不能只找 header（第一篇之前）。
func TestParseArticleGPAfterArticle(t *testing.T) {
	page := `<html><head><title>【討論】測試 - 巴哈姆特</title></head><body>
<div class="cbox_man"><a href="home.php?owner=tester">作者</a><span>2026-12-01 10:00:00</span></div>
<article class="cbox_txt" id="cf1">內文</article>
<div class="toolbar"><span class="tool-num gp-count" id="gp_1">476</span></div>
</body></html>`
	a, err := ParseArticle(3, page)
	if err != nil {
		t.Fatalf("ParseArticle: %v", err)
	}
	if a.GP != 476 {
		t.Fatalf("GP = %d，預期 476（互動區在文章之後）", a.GP)
	}
}

func TestParseArticleRejectsEmpty(t *testing.T) {
	if _, err := ParseArticle(1, "<html><body>沒有文章</body></html>"); err == nil {
		t.Fatal("沒有標題與內文時應回錯誤")
	}
}

func TestParseArticleTitleSuffix(t *testing.T) {
	a, err := ParseArticle(2, `<html><head><title>【討論】測試 - 巴哈姆特</title></head>`+
		`<body><article class="cbox_txt" id="cf1">x</article></body></html>`)
	if err != nil {
		t.Fatalf("ParseArticle: %v", err)
	}
	if a.Title != "【討論】測試" {
		t.Fatalf("Title = %q", a.Title)
	}
}

// 回文樣本：對應手機版實際結構（cbox_man 作者／時間／樓層 ＋ cbox_txt article）。
const repliesFixture = `<html><head><title>【討論】#67 十二月挑戰 LV.10 通關隊長彙整 @神魔之塔 哈啦板 - 巴哈姆特</title></head><body>
<div class="cbox_man ">
<div class="cbox_man-author">
<a href="/home/home.php?owner=kh567v"><img src="a.png"></a>
<span>成 (kh567v)</span>
<span>2026-11-30 12:13:28</span>
</div>
<span class="cbox_man-floor">#1</span>
</div>
<article class="cbox_txt" id="cf1">彙整串收錄規則：所有通關記錄一律0石論。</article>
<div class="cbox_man ">
<div class="cbox_man-author">
<a href="/home/home.php?owner=Azisses123"><img src="b.png"></a>
<span>貓耳單推 (Azisses123)</span>
<span>2026-12-04 13:46:20</span>
</div>
<span class="cbox_man-floor">#48</span>
</div>
<article class="cbox_txt" id="cf48">11201/54/1 排行</article>
<div class="cbox_man ">
<div class="cbox_man-author">
<a href="/home/home.php?owner=a467980903"><img src="c.png"></a>
<span>黑熊仔 (a467980903)</span>
<span>2026-12-05 00:10:55</span>
</div>
<span class="cbox_man-floor">#49</span>
</div>
<article class="cbox_txt" id="cf49">代發10048 1 60<br>https://youtu.be/x</article>
</body></html>`

func TestParseReplies(t *testing.T) {
	rs := ParseReplies(repliesFixture)
	if len(rs) != 2 {
		t.Fatalf("回文數 = %d，預期 2（略過第一樓）：%+v", len(rs), rs)
	}
	if rs[0].Floor != 48 || rs[0].Author != "Azisses123" || rs[0].PostedAt != "2026-12-04 13:46:20" {
		t.Fatalf("第 48 樓欄位不符：%+v", rs[0])
	}
	if rs[0].Body != "11201/54/1 排行" {
		t.Fatalf("第 48 樓內文 = %q", rs[0].Body)
	}
	if rs[1].Floor != 49 || !strings.Contains(rs[1].Body, "代發10048") || !strings.Contains(rs[1].Body, "youtu.be") {
		t.Fatalf("第 49 樓 = %+v", rs[1])
	}
}

func TestParseTotalPages(t *testing.T) {
	page := `<select onchange="changePage(this.value, 1);">` +
		`<option value="1" selected>1 頁 / 4 頁</option>` +
		`<option value="2">2 頁 / 4 頁</option>` +
		`<option value="3">3 頁 / 4 頁</option>` +
		`<option value="4">4 頁 / 4 頁</option></select>`
	if got := parseTotalPages(page); got != 4 {
		t.Fatalf("parseTotalPages = %d，預期 4", got)
	}
	if got := parseTotalPages(`<html><body>沒有選單</body></html>`); got != 1 {
		t.Fatalf("無選單時 = %d，預期 1", got)
	}
}

// FetchThread 對標題含「彙整」的討論串應逐頁抓完回文（page=2、page=3…）。
func TestFetchThreadPaginates(t *testing.T) {
	var requested []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		page := r.URL.Query().Get("page")
		requested = append(requested, page)
		if page == "" || page == "1" {
			fmt.Fprint(w, `<html><head><title>【討論】十二月挑戰 LV.10 通關隊長彙整 @神魔之塔 哈啦板 - 巴哈姆特</title></head><body>`+
				`<select onchange="changePage(this.value, 1);"><option value="1" selected>1 頁 / 2 頁</option><option value="2">2 頁 / 2 頁</option></select>`+
				`<div class="cbox_man "><a href="/home/home.php?owner=op">op</a><span>2026-11-30 12:00:00</span><span class="cbox_man-floor">#1</span></div>`+
				`<article class="cbox_txt" id="cf1">彙整串收錄規則。</article>`+
				`<div class="cbox_man "><a href="/home/home.php?owner=a1">a1</a><span>2026-12-01 10:00:00</span><span class="cbox_man-floor">#2</span></div>`+
				`<article class="cbox_txt" id="cf2">11201/54/1 排行</article></body></html>`)
			return
		}
		fmt.Fprint(w, `<html><body>`+
			`<div class="cbox_man "><a href="/home/home.php?owner=a2">a2</a><span>2026-12-02 10:00:00</span><span class="cbox_man-floor">#21</span></div>`+
			`<article class="cbox_txt" id="cf21">10048 1 60</article></body></html>`)
	}))
	defer srv.Close()
	c := &Client{HTTP: srv.Client(), Base: srv.URL, MinInterval: 0}
	th, err := c.FetchThread(context.Background(), 732325, ThreadOptions{})
	if err != nil {
		t.Fatalf("FetchThread: %v", err)
	}
	if th.Article.Title != "【討論】十二月挑戰 LV.10 通關隊長彙整" {
		t.Fatalf("Title = %q", th.Article.Title)
	}
	if th.TotalPages != 2 || !th.Complete {
		t.Fatalf("TotalPages = %d、Complete = %v，預期 2／true", th.TotalPages, th.Complete)
	}
	if len(th.Replies) != 2 || th.Replies[0].Floor != 2 || th.Replies[1].Floor != 21 {
		t.Fatalf("回文 = %+v", th.Replies)
	}
	if len(requested) != 2 {
		t.Fatalf("請求頁數 = %v，預期 2 次（第一頁＋page=2）", requested)
	}
}

// 刪文佔位（有 cbox_man、沒有 cbox_txt）不可把下一樓的內文配到前一樓。
func TestParseRepliesSkipsDeletedFloor(t *testing.T) {
	page := `<div class="cbox_man "><a href="/home/home.php?owner=x">x</a><span>2026-12-01 10:00:00</span><span class="cbox_man-floor">#5</span></div>` +
		`<div class="cbox_man "><a href="/home/home.php?owner=y">y</a><span>2026-12-01 11:00:00</span><span class="cbox_man-floor">#6</span></div>` +
		`<article class="cbox_txt" id="cf6">正常回文</article>`
	rs := ParseReplies(page)
	if len(rs) != 1 || rs[0].Floor != 6 || rs[0].Body != "正常回文" || rs[0].Author != "y" {
		t.Fatalf("刪文佔位配對錯誤：%+v", rs)
	}
}

// cbox_man 帶額外 class 時仍要解析出回文（與 cbox_txt 的容忍一致），
// 否則整頁回文為空、complete 誤判為 true 會清掉既有資料。
func TestParseRepliesClassVariant(t *testing.T) {
	page := `<div class="cbox_man cbox_man--reply"><a href="/home/home.php?owner=z">z</a><span>2026-12-01 12:00:00</span><span class="cbox_man-floor">#7</span></div>` +
		`<article class="cbox_txt" id="cf7">變體回文</article>`
	rs := ParseReplies(page)
	if len(rs) != 1 || rs[0].Floor != 7 || rs[0].Body != "變體回文" {
		t.Fatalf("class 變體解析失敗：%+v", rs)
	}
}

// page=2 回 200 但沒有文章（維護頁／防爬頁）時不可宣稱完整抓取。
func TestFetchThreadIncompleteOnEmptyPage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("page") == "2" {
			fmt.Fprint(w, `<html><head><title>系統維護中</title></head><body>維護中</body></html>`)
			return
		}
		fmt.Fprint(w, `<html><head><title>【討論】十二月挑戰 通關隊長彙整 @神魔之塔 哈啦板 - 巴哈姆特</title></head><body>`+
			`<select onchange="changePage(this.value, 1);"><option value="1" selected>1 頁 / 2 頁</option><option value="2">2 頁 / 2 頁</option></select>`+
			`<div class="cbox_man "><a href="/home/home.php?owner=op">op</a><span>2026-11-30 12:00:00</span><span class="cbox_man-floor">#1</span></div>`+
			`<article class="cbox_txt" id="cf1">收錄規則。</article>`+
			`<div class="cbox_man "><a href="/home/home.php?owner=a1">a1</a><span>2026-12-01 10:00:00</span><span class="cbox_man-floor">#2</span></div>`+
			`<article class="cbox_txt" id="cf2">11201/54/1 排行</article></body></html>`)
	}))
	defer srv.Close()
	c := &Client{HTTP: srv.Client(), Base: srv.URL, MinInterval: 0}
	th, err := c.FetchThread(context.Background(), 732325, ThreadOptions{})
	if err != nil {
		t.Fatalf("FetchThread: %v", err)
	}
	if th.Complete {
		t.Fatal("第 2 頁解析 0 則回文時 Complete 應為 false（否則 prune 會清掉既有回文）")
	}
	if len(th.Replies) != 1 || th.Replies[0].Floor != 2 {
		t.Fatalf("第一頁回文 = %+v", th.Replies)
	}
}

// 站方忽略 page 參數、每頁都回第一頁時（樓層全重複）也不可宣稱完整抓取。
func TestFetchThreadIncompleteOnRepeatedPage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `<html><head><title>【討論】十二月挑戰 通關隊長彙整 @神魔之塔 哈啦板 - 巴哈姆特</title></head><body>`+
			`<select onchange="changePage(this.value, 1);"><option value="1" selected>1 頁 / 2 頁</option><option value="2">2 頁 / 2 頁</option></select>`+
			`<div class="cbox_man "><a href="/home/home.php?owner=op">op</a><span>2026-11-30 12:00:00</span><span class="cbox_man-floor">#1</span></div>`+
			`<article class="cbox_txt" id="cf1">收錄規則。</article>`+
			`<div class="cbox_man "><a href="/home/home.php?owner=a1">a1</a><span>2026-12-01 10:00:00</span><span class="cbox_man-floor">#2</span></div>`+
			`<article class="cbox_txt" id="cf2">11201/54/1 排行</article></body></html>`)
	}))
	defer srv.Close()
	c := &Client{HTTP: srv.Client(), Base: srv.URL, MinInterval: 0}
	th, err := c.FetchThread(context.Background(), 732325, ThreadOptions{})
	if err != nil {
		t.Fatalf("FetchThread: %v", err)
	}
	if th.Complete {
		t.Fatal("page=2 回傳重複樓層時 Complete 應為 false")
	}
	if len(th.Replies) != 1 {
		t.Fatalf("重複樓層應去重：%+v", th.Replies)
	}
}
