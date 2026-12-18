package forum

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"unicode/utf8"
)

// 巴哈站內搜尋 API（/forum/v2/search.php）回應樣本（依實際 JSON 結構精簡）：
// 一筆第一樓命中（含關鍵字標記與 HTML 實體）、一筆回文命中（articleType=reply、
// floor=59）並附一筆巴哈標示的同串相關命中（related）。
const apiSearchFixture = `{"data":{
 "result":[
  {"sn":4251600,"snA":732417,"bsn":23805,"title":"【攻略】海馬瀨人＆歐貝利斯克的巨神兵3成就通關， 為歌姬獻上喝采地獄級",
   "content":"時光牌: 名叫征服的遊戲 (拉普牌) 血量要求: 649696 & 更多",
   "contentHtml":"時光牌: 名叫征服的遊戲 (<span class=\"search-result_keyword\">拉普牌</span>) 血量要求: 649696 &amp; 更多",
   "titleHtml":"【攻略】海馬瀨人",
   "author":"poinxermiku","subbtitle":"攻略心得","time":"2026-12-08","gp":2,"floor":1,"articleType":"firstFloor","related":[]},
  {"sn":4252107,"snA":732464,"bsn":23805,"title":"RE:【討論】#48『承擔罪孽的擁抱』夢魘級 通關隊長彙整",
   "content":"莎士比亞牌好強 可以轉三直行心還能減傷90%",
   "contentHtml":"<span class=\"search-result_keyword\">莎士比亞牌</span>好強 可以轉三直行心還能減傷90% 11263&#x2F;59&#x2F;1",
   "author":"HongRenChen","subbtitle":"綜合討論","time":"2026-12-15","gp":3,"floor":59,"articleType":"reply",
   "related":[
    {"sn":4252260,"snA":732464,"title":"RE:【討論】#48 彙整","content":"11263火城之內 59莎士比亞牌 1排行榜",
     "contentHtml":"11263火城之內 59<span class=\"search-result_keyword\">莎士比亞牌</span> 1排行榜",
     "author":"daniel88314","subbtitle":"綜合討論","time":"2026-12-17","gp":5,"floor":93,"articleType":"reply","related":[]}
   ]}
 ],
 "total":17,"totalPage":1,"currentPage":1,"keyword":"拉普牌","bsn":23805
}}`

func TestParseAPISearch(t *testing.T) {
	hits, total, err := ParseAPISearch([]byte(apiSearchFixture))
	if err != nil {
		t.Fatalf("ParseAPISearch: %v", err)
	}
	if total != 17 {
		t.Fatalf("total=%d，預期 17", total)
	}
	if len(hits) != 3 {
		t.Fatalf("hits=%d，預期 3（2 主結果＋1 related）", len(hits))
	}
	h := hits[0]
	if h.ThreadID != 732417 || h.Title != "【攻略】海馬瀨人＆歐貝利斯克的巨神兵3成就通關， 為歌姬獻上喝采地獄級" {
		t.Errorf("第一筆 id/title = %d / %q", h.ThreadID, h.Title)
	}
	if h.SubBoard != "攻略心得" || h.Date != "2026-12-08" || h.GP != 2 || h.Author != "poinxermiku" {
		t.Errorf("第一筆資訊欄位 = %+v", h)
	}
	if !strings.Contains(h.Snippet, "【拉普牌】") || !strings.Contains(h.Snippet, "& 更多") {
		t.Errorf("摘要應保留【】標記並解 HTML 實體：%q", h.Snippet)
	}
	if h.ArticleType != "firstFloor" || h.Floor != 1 || h.Related {
		t.Errorf("第一筆位置欄位 = %+v", h)
	}
	if !strings.Contains(h.URL, "snA=732417") {
		t.Errorf("url = %q", h.URL)
	}

	r := hits[1]
	if r.ThreadID != 732464 || r.ArticleType != "reply" || r.Floor != 59 || r.Related || r.Author != "HongRenChen" || r.Date != "2026-12-15" || r.GP != 3 || r.SubBoard != "綜合討論" {
		t.Errorf("回文命中 = %+v", r)
	}
	if !strings.HasPrefix(r.Snippet, "【莎士比亞牌】好強") || !strings.Contains(r.Snippet, "11263/59/1") {
		t.Errorf("回文摘要 = %q（應含【】與解碼後的 /）", r.Snippet)
	}

	// related 命中排在主結果之後並標 related=true；同串不同樓層不算重複。
	rel := hits[2]
	if !rel.Related || rel.ThreadID != 732464 || rel.Floor != 93 || rel.ArticleType != "reply" || rel.Author != "daniel88314" || rel.GP != 5 {
		t.Errorf("related 命中 = %+v", rel)
	}
	if !strings.Contains(rel.Snippet, "59【莎士比亞牌】 1排行榜") {
		t.Errorf("related 摘要 = %q", rel.Snippet)
	}
}

func TestParseAPISearchZeroAndBroken(t *testing.T) {
	// 0 筆：result 為空或 null 都算正常 0 筆。
	for _, body := range []string{
		`{"data":{"result":[],"total":0,"totalPage":0,"currentPage":1}}`,
		`{"data":{"result":null,"total":0}}`,
	} {
		hits, total, err := ParseAPISearch([]byte(body))
		if err != nil || total != 0 || len(hits) != 0 {
			t.Errorf("%s → hits=%d total=%d err=%v", body, len(hits), total, err)
		}
	}
	// 非 JSON（維護頁／防爬頁）、沒有 data、JSON 型別錯誤 → 錯誤。
	for _, body := range []string{
		`<html><body>系統維護中</body></html>`,
		`{}`,
		`{"error":{"code":500,"message":"boom"}}`,
		`{"data":"oops"}`,
		`{`,
	} {
		if _, _, err := ParseAPISearch([]byte(body)); err == nil {
			t.Errorf("%q 應回錯誤", body)
		}
	}

	// 缺 snA／空標題略過；同 sn 重複只收一次（主結果優先於 related）；缺摘要時退回 content。
	body := `{"data":{"total":9,"result":[
	 {"sn":1,"snA":100,"title":"正常一","contentHtml":"摘要一","author":"甲","subbtitle":"攻略心得","time":"2026-12-08","gp":2,"floor":1,"articleType":"firstFloor","related":[]},
	 {"sn":2,"snA":0,"title":"缺編號","contentHtml":"x","related":[]},
	 {"sn":3,"snA":102,"title":"   ","contentHtml":"x","related":[]},
	 {"sn":4,"snA":103,"title":"缺摘要","content":"純文字摘要","articleType":"reply","floor":-1,"related":[
	   {"sn":5,"snA":103,"title":"相關","contentHtml":"<span class=\"search-result_keyword\">相關</span>片段","author":"乙","gp":1,"floor":7,"articleType":"reply","related":[]},
	   {"sn":1,"snA":100,"title":"重複主結果","contentHtml":"dup","related":[]},
	   {"sn":6,"snA":103,"title":"相關無樓層","contentHtml":"x","floor":-1,"articleType":null,"related":[]}
	 ]},
	 {"sn":7,"snA":104,"title":"related 同樓層同 sn 不重複","contentHtml":"y","related":[]}
	]}}`
	hits, total, err := ParseAPISearch([]byte(body))
	if err != nil {
		t.Fatalf("ParseAPISearch: %v", err)
	}
	if total != 9 {
		t.Errorf("total = %d，預期 9", total)
	}
	// 主結果：正常一(100)、缺摘要(103)、104；related：相關(103,f7)、相關無樓層(103)、重複 sn=1 略過。
	if len(hits) != 5 {
		t.Fatalf("hits = %d，預期 5：%+v", len(hits), hits)
	}
	if hits[0].ThreadID != 100 || hits[0].Floor != 1 || hits[0].Snippet != "摘要一" {
		t.Errorf("hits[0] = %+v", hits[0])
	}
	if hits[1].ThreadID != 103 || hits[1].Snippet != "純文字摘要" || hits[1].Floor != 0 || hits[1].ArticleType != "reply" {
		t.Errorf("缺摘要命中 = %+v（floor<=0 應省略）", hits[1])
	}
	if hits[2].ThreadID != 104 || hits[2].Related {
		t.Errorf("hits[2] = %+v", hits[2])
	}
	if hits[3].Related != true || hits[3].Snippet != "【相關】片段" || hits[3].Floor != 7 || hits[3].Author != "乙" || hits[3].GP != 1 {
		t.Errorf("related 命中 = %+v", hits[3])
	}
	if hits[4].Related != true || hits[4].Floor != 0 || hits[4].ThreadID != 103 {
		t.Errorf("無樓層 related = %+v", hits[4])
	}
}

func TestParseAPISearchClip(t *testing.T) {
	longTitle := strings.Repeat("題", 250)
	longContent := strings.Repeat("測", 500)
	body := fmt.Sprintf(`{"data":{"total":1,"result":[{"sn":1,"snA":200,"title":%q,"contentHtml":%q,"related":[]}]}}`,
		longTitle, longContent)
	hits, _, err := ParseAPISearch([]byte(body))
	if err != nil || len(hits) != 1 {
		t.Fatalf("ParseAPISearch: hits=%d err=%v", len(hits), err)
	}
	h := hits[0]
	if n := utf8.RuneCountInString(h.Title); n != 201 || !strings.HasSuffix(h.Title, "…") {
		t.Errorf("超長標題應裁成 200 字＋…：%d rune", n)
	}
	if n := utf8.RuneCountInString(h.Snippet); n != 401 || !strings.HasSuffix(h.Snippet, "…") {
		t.Errorf("超長摘要應裁成 400 字＋…：%d rune", n)
	}
	if clipRunes("甲乙丙", 3) != "甲乙丙" || clipRunes("甲乙丙丁", 3) != "甲乙丙…" || clipRunes("甲乙", 0) != "甲乙" {
		t.Errorf("clipRunes 邊界不符")
	}
}

func TestClientSearchWeb(t *testing.T) {
	var gotPath, gotQuery, gotPage, gotReferer, gotPathRaw string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/forum/v2/search.php" {
			http.NotFound(w, r)
			return
		}
		gotPath = r.URL.Path
		gotQuery = r.URL.Query().Get("q")
		gotPage = r.URL.Query().Get("page")
		gotReferer = r.Referer()
		gotPathRaw = r.RequestURI
		fmt.Fprint(w, apiSearchFixture)
	}))
	defer srv.Close()

	if b := (&Client{}).apiBase(); b != DefaultAPIBase {
		t.Errorf("APIBase 空字串應回 DefaultAPIBase：%q", b)
	}
	c := &Client{HTTP: srv.Client(), Base: srv.URL, APIBase: srv.URL + "/", MinInterval: 0}
	if b := c.apiBase(); b != srv.URL {
		t.Errorf("apiBase 應去除尾斜線：%q", b)
	}
	hits, total, err := c.SearchWeb(context.Background(), "拉普牌 時光牌", 2)
	if err != nil {
		t.Fatalf("SearchWeb: %v", err)
	}
	if gotPath != "/forum/v2/search.php" || gotQuery != "拉普牌 時光牌" || gotPage != "2" {
		t.Errorf("請求 = %s q=%q page=%q", gotPath, gotQuery, gotPage)
	}
	if gotReferer != "https://search.gamer.com.tw/" {
		t.Errorf("Referer = %q", gotReferer)
	}
	if !strings.Contains(gotPathRaw, "bsn=23805") || !strings.Contains(gotPathRaw, "%20") {
		t.Errorf("查詢字串應以 %%20 表示空白且帶 bsn=23805：%s", gotPathRaw)
	}
	if total != 17 || len(hits) != 3 {
		t.Errorf("total=%d hits=%d", total, len(hits))
	}
	// page<=0 正規化為 1；特殊字元（+ & % #）正確編碼。
	if _, _, err := c.SearchWeb(context.Background(), "拉普牌 26號 + 100% & #1", 0); err != nil {
		t.Fatalf("SearchWeb 特殊字元: %v", err)
	}
	if gotPage != "1" {
		t.Errorf("page<=0 應正規化為 1：%q", gotPage)
	}
	rawQ := strings.SplitN(gotPathRaw, "?", 2)[1]
	if strings.Contains(rawQ, " ") || strings.Contains(rawQ, "+") {
		t.Errorf("空白應編碼為 %%20：%s", rawQ)
	}
	if !strings.Contains(rawQ, "%2B") || !strings.Contains(rawQ, "%26") || !strings.Contains(rawQ, "%23") || !strings.Contains(rawQ, "%25") {
		t.Errorf("特殊字元 + & # %% 應編碼：%s", rawQ)
	}
	if vals, err := url.ParseQuery(rawQ); err != nil {
		t.Errorf("ParseQuery: %v", err)
	} else if vals.Get("q") != "拉普牌 26號 + 100% & #1" || vals.Get("bsn") != BoardBSN || vals.Get("page") != "1" {
		t.Errorf("解碼後 = q:%q bsn:%q page:%q", vals.Get("q"), vals.Get("bsn"), vals.Get("page"))
	}
	if _, _, err := c.SearchWeb(context.Background(), "   ", 1); err == nil {
		t.Error("空白關鍵字應回錯誤")
	}
	// 非 JSON 回應 → 錯誤。
	srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "<html>bad</html>")
	}))
	defer srv2.Close()
	c2 := &Client{HTTP: srv2.Client(), Base: srv2.URL, APIBase: srv2.URL, MinInterval: 0}
	if _, _, err := c2.SearchWeb(context.Background(), "拉普牌", 1); err == nil {
		t.Error("無法解析的回應應回錯誤")
	}
}
