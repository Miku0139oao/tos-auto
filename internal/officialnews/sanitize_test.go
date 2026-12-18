package officialnews

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestSanitizeContentStripsDangerousMarkup(t *testing.T) {
	raw := `<script>alert("x")</script><style>p{color:red}</style>` +
		`<!-- comment --><p onclick="evil()" style="color:red" class="c" id="i" data-x="1">Hello <b>world</b></p>` +
		`<form action="/x"><input name="a"><button>go</button></form>` +
		`<svg><script>alert(2)</script></svg><math><mi>x</mi></math>` +
		`<noscript><img src="https://example.com/n.png"></noscript>` +
		`<template><p>tpl</p></template><object data="x"></object><embed src="y">`
	got := SanitizeContent(raw)
	for _, bad := range []string{"script", "style", "onclick", "style=", "class=", "id=", "data-x", "<form", "<input", "<button", "<svg", "<math", "<noscript", "<template", "<object", "<embed", "alert", "comment", "tpl"} {
		if strings.Contains(got.HTML, bad) {
			t.Errorf("清理後 HTML 不應含 %q：%s", bad, got.HTML)
		}
	}
	if got.HTML != `<p>Hello <b>world</b></p>` {
		t.Errorf("HTML = %q，期望 <p>Hello <b>world</b></p>", got.HTML)
	}
	if got.Text != "Hello world" {
		t.Errorf("Text = %q，期望 Hello world", got.Text)
	}
	if len(got.Images) != 0 {
		t.Errorf("Images = %v，noscript 內的圖應被丟棄", got.Images)
	}
}

func TestSanitizeContentUnwrapsUnknownTags(t *testing.T) {
	raw := `<span style="x">前<font color="red">中</font><mark>後</mark></span><section><p>段落</p></section>`
	got := SanitizeContent(raw)
	if got.HTML != "前中後<p>段落</p>" {
		t.Errorf("HTML = %q", got.HTML)
	}
	if got.Text != "前中後\n段落" {
		t.Errorf("Text = %q", got.Text)
	}
}

func TestSanitizeContentPreservesSafeAttributes(t *testing.T) {
	raw := `<table><tr><th colspan="2">標題</th></tr>` +
		`<tr><td rowspan="2">甲</td><td colspan="0">乙</td><td colspan="999">丙</td><td colspan="x">丁</td><td onclick="x" style="y">戊</td></tr></table>` +
		`<ol start="3"><li>三</li></ol><ol start="-1"><li>x</li></ol>` +
		`<details open><summary>摘要</summary>內容</details><details>收合</details>`
	got := SanitizeContent(raw)
	for _, want := range []string{
		`<th colspan="2">標題</th>`,
		`<td rowspan="2">甲</td>`,
		`<td>乙</td>`, `<td>丙</td>`, `<td>丁</td>`, `<td>戊</td>`,
		`<ol start="3">`, `<details open="">`,
	} {
		if !strings.Contains(got.HTML, want) {
			t.Errorf("HTML 缺少 %q：%s", want, got.HTML)
		}
	}
	if strings.Count(got.HTML, "start=") != 1 {
		t.Errorf("只有合法 start 應保留：%s", got.HTML)
	}
	if strings.Count(got.HTML, "open=") != 1 {
		t.Errorf("只有帶 open 的 details 應保留 open：%s", got.HTML)
	}
	for _, bad := range []string{"onclick", "style=", "colspan=\"0\"", "colspan=\"999\"", "colspan=\"x\"", "start=\"-1\""} {
		if strings.Contains(got.HTML, bad) {
			t.Errorf("HTML 不應含 %q：%s", bad, got.HTML)
		}
	}
}

func TestSanitizeContentLinks(t *testing.T) {
	raw := `<p><a href="http://example.com/x?a=1&amp;b=2" target="_self" rel="opener" onclick="x">外</a>` +
		`<a href="/news/1">相對</a><a href="mailto:a@b.com">信</a>` +
		`<a href="javascript:alert(1)">壞</a><a href="#top">錨</a><a href="data:text/html,x">資</a>` +
		`<a href="  https://example.com/y  ">空</a><a href="//example.com/z">協</a><a>無</a></p>`
	got := SanitizeContent(raw)
	for _, want := range []string{
		`<a href="https://example.com/x?a=1&amp;b=2" target="_blank" rel="noopener noreferrer nofollow">外</a>`,
		`<a href="https://towerofsaviors.com/news/1" target="_blank" rel="noopener noreferrer nofollow">相對</a>`,
		`<a href="mailto:a@b.com" target="_blank" rel="noopener noreferrer nofollow">信</a>`,
		`<a href="https://example.com/y" target="_blank" rel="noopener noreferrer nofollow">空</a>`,
		`<a href="https://example.com/z" target="_blank" rel="noopener noreferrer nofollow">協</a>`,
	} {
		if !strings.Contains(got.HTML, want) {
			t.Errorf("HTML 缺少 %q：%s", want, got.HTML)
		}
	}
	for _, bad := range []string{"javascript", "data:", "#top", "target=\"_self\"", "rel=\"opener\"", "onclick", "無</a>"} {
		if strings.Contains(got.HTML, bad) {
			t.Errorf("HTML 不應含 %q：%s", bad, got.HTML)
		}
	}
	// 不合格的連結拆掉 <a> 但保留文字。
	if got.Text != "外相對信壞錨資空協無" {
		t.Errorf("Text = %q", got.Text)
	}
}

func TestSanitizeContentImages(t *testing.T) {
	raw := `<p><img src="https://i2.wp.com/towerofsaviors.com/wp-content/uploads/2026/12/a.png?resize=800%2C600&amp;ssl=1" alt="  示意   圖  " width="800" height="600" srcset="x 2x" class="wp-image" style="border:0"></p>` +
		`<img src="http://www.towerofsaviors.com/wp-content/uploads/b.jpg">` +
		`<img src="http://example.com/c.png#frag">` +
		`<img src="https://i2.wp.com/towerofsaviors.com/wp-content/uploads/2026/12/a.png?resize=200%2C100">` +
		`<img src="data:image/png;base64,AAAA"><img src="/relative.png"><img src="javascript:alert(1)"><img src="https://i0.wp.com/"><img>`
	got := SanitizeContent(raw)
	if strings.Count(got.HTML, "<img ") != 4 {
		t.Fatalf("應保留 4 張圖：%s", got.HTML)
	}
	for _, want := range []string{
		`<img src="https://i0.wp.com/towerofsaviors.com/wp-content/uploads/2026/12/a.png?ssl=1&amp;w=1200" alt="示意 圖" width="800" height="600" loading="lazy" decoding="async"/>`,
		`<img src="https://i0.wp.com/towerofsaviors.com/wp-content/uploads/b.jpg?ssl=1&amp;w=1200" alt="" loading="lazy" decoding="async"/>`,
		`<img src="https://example.com/c.png" alt="" loading="lazy" decoding="async"/>`,
	} {
		if !strings.Contains(got.HTML, want) {
			t.Errorf("HTML 缺少 %q：%s", want, got.HTML)
		}
	}
	for _, bad := range []string{"srcset", "class=", "style=", "data:", "relative.png", "javascript"} {
		if strings.Contains(got.HTML, bad) {
			t.Errorf("HTML 不應含 %q：%s", bad, got.HTML)
		}
	}
	// 同圖不同 query 正規化後相同 → Images 去重，依出現順序。
	if len(got.Images) != 3 {
		t.Fatalf("Images = %v，期望 3 個（去重）", got.Images)
	}
	if got.Images[0] != "https://i0.wp.com/towerofsaviors.com/wp-content/uploads/2026/12/a.png?ssl=1&w=1200" {
		t.Errorf("Images[0] = %q", got.Images[0])
	}
	if got.Images[1] != "https://i0.wp.com/towerofsaviors.com/wp-content/uploads/b.jpg?ssl=1&w=1200" {
		t.Errorf("Images[1] = %q", got.Images[1])
	}
	if got.Images[2] != "https://example.com/c.png" {
		t.Errorf("Images[2] = %q", got.Images[2])
	}
	if got.Text != "" {
		t.Errorf("純圖片內文 Text 應為空，實得 %q", got.Text)
	}
}

func TestSanitizeContentAltTruncated(t *testing.T) {
	long := strings.Repeat("字", 250)
	got := SanitizeContent(`<img src="https://example.com/a.png" alt="` + long + `">`)
	wantAlt := strings.Repeat("字", 200)
	if !strings.Contains(got.HTML, `alt="`+wantAlt+`"`) || strings.Contains(got.HTML, strings.Repeat("字", 201)) {
		t.Errorf("alt 應截為 200 字：%s", got.HTML)
	}
}

func TestSanitizeContentYouTube(t *testing.T) {
	raw := `<iframe src="https://www.youtube.com/embed/dQw4w9WgXcQ?rel=0" width="560" height="315" frameborder="0" allow="autoplay"></iframe>` +
		`<iframe src="//www.youtube.com/embed/abc_123-XYZ"></iframe>` +
		`<iframe src="https://www.youtube-nocookie.com/embed/xyz789"></iframe>` +
		`<iframe src="https://www.youtube.com/watch?v=dQw4w9WgXcQ"></iframe>` +
		`<iframe src="https://evil.example/embed/dQw4w9WgXcQ"></iframe>` +
		`<iframe src="https://www.youtube.com/embed/short"></iframe>` +
		`<iframe src="javascript:alert(1)"></iframe><iframe></iframe>`
	got := SanitizeContent(raw)
	if strings.Count(got.HTML, "<iframe ") != 3 {
		t.Fatalf("應保留 3 個 YouTube iframe：%s", got.HTML)
	}
	for _, want := range []string{
		`src="https://www.youtube-nocookie.com/embed/dQw4w9WgXcQ"`,
		`src="https://www.youtube-nocookie.com/embed/abc_123-XYZ"`,
		`src="https://www.youtube-nocookie.com/embed/xyz789"`,
		`title="YouTube 影片"`, `loading="lazy"`, `referrerpolicy="strict-origin-when-cross-origin"`, `allowfullscreen=""`,
	} {
		if !strings.Contains(got.HTML, want) {
			t.Errorf("HTML 缺少 %q：%s", want, got.HTML)
		}
	}
	for _, bad := range []string{"evil", "watch?v=", "short", "javascript", "frameborder", "allow=\"autoplay\"", "width=\"560\""} {
		if strings.Contains(got.HTML, bad) {
			t.Errorf("HTML 不應含 %q：%s", bad, got.HTML)
		}
	}
	if got.Text != "" {
		t.Errorf("iframe 不應產生文字，實得 %q", got.Text)
	}
}

func TestSanitizeContentTextFromTableAndLists(t *testing.T) {
	raw := `<p>第一段<br>第二行</p><table><tr><th>卡</th><th>技能</th></tr>` +
		`<tr><td>莫莉</td><td>水之力量<br>二行</td></tr><tr><td>合併</td></tr></table>` +
		`<ul><li>項目一</li><li>項目二<ul><li>子項</li></ul></li></ul>` +
		`<h2>標題　全形</h2><pre>a   b</pre>`
	got := SanitizeContent(raw)
	want := strings.Join([]string{
		"第一段",
		"第二行",
		"卡 ｜ 技能",
		"莫莉 ｜ 水之力量",
		"二行",
		"合併",
		"- 項目一",
		"- 項目二",
		"- 子項",
		"標題 全形",
		"a b",
	}, "\n")
	if got.Text != want {
		t.Errorf("Text =\n%s\n期望\n%s", got.Text, want)
	}
	// HTML 仍保留表格與清單結構。
	for _, wantTag := range []string{"<table>", "<th>卡</th>", "<td>水之力量<br/>二行</td>", "<ul>", "<li>項目一</li>", "<h2>標題　全形</h2>", "<pre>a   b</pre>"} {
		if !strings.Contains(got.HTML, wantTag) {
			t.Errorf("HTML 缺少 %q：%s", wantTag, got.HTML)
		}
	}
}

func TestSanitizeContentEmptyAndPlainText(t *testing.T) {
	if got := SanitizeContent(""); got.HTML != "" || got.Text != "" || len(got.Images) != 0 {
		t.Errorf("空輸入 = %+v", got)
	}
	if got := SanitizeContent("   \n  "); got.HTML != "" || got.Text != "" {
		t.Errorf("空白輸入 = %+v", got)
	}
	got := SanitizeContent("a < b & c > d")
	if got.Text != "a < b & c > d" {
		t.Errorf("Text = %q", got.Text)
	}
	if !strings.Contains(got.HTML, "a &lt; b &amp; c &gt; d") {
		t.Errorf("HTML 應跳脫文字：%q", got.HTML)
	}
}

func TestNormalizeTitle(t *testing.T) {
	cases := map[string]string{
		"慶祝活動 &#8211; 測試 &amp; 更多":       "慶祝活動 – 測試 & 更多",
		"標題<br>第二行\n第三行":                 "標題 第二行 第三行",
		"<strong>粗</strong>　全形   空白":     "粗 全形 空白",
		"  &#8220;引號&#8221;  ":           "“引號”",
		"":                               "",
		"&lt;td data-sheets-value=1&gt;": "<td data-sheets-value=1>",
	}
	for in, want := range cases {
		if got := NormalizeTitle(in); got != want {
			t.Errorf("NormalizeTitle(%q) = %q，期望 %q", in, got, want)
		}
	}
}

func TestDeriveCategory(t *testing.T) {
	cases := []struct {
		title string
		cats  []string
		want  string
	}{
		{"慶祝活動 2026.12.14~12.20 每週慶祝活動", []string{"公告"}, CelebrationCategory},
		{" 慶祝活動 – 週年慶", []string{"遊戲新聞", "公告"}, CelebrationCategory},
		{"全新慶祝活動開跑", []string{"公告"}, "公告"},
		{"每週新聞稿", []string{"遊戲新聞", "新聞稿"}, "新聞稿"},
		{"版本更新 2026.7", []string{"遊戲新聞", "版本更新"}, "版本更新"},
		{"公告", []string{"遊戲新聞", "公告"}, "公告"},
		{"綜合公告", []string{"遊戲新聞", "綜合公告"}, "綜合公告"},
		{"十萬個為神魔", []string{"十萬個為神魔"}, "十萬個為神魔"},
		{"未知分類", []string{"Zeta", "Alpha"}, "Alpha"},
		{"只有空白分類", []string{" ", ""}, OtherCategory},
		{"沒有分類", nil, OtherCategory},
		{"去空白後命中", []string{" 公告 "}, "公告"},
	}
	for _, c := range cases {
		if got := DeriveCategory(c.title, c.cats); got != c.want {
			t.Errorf("DeriveCategory(%q, %v) = %q，期望 %q", c.title, c.cats, got, c.want)
		}
	}
}

func TestSummaryOf(t *testing.T) {
	// 內文開頭重複標題（含空格差異）→ 略過標題再取摘要。
	title := "慶祝活動 2026.12.14~12.20 每週慶祝活動"
	text := "慶祝活動2026.12.14~12.20 每週慶祝活動\n\n★ 第一彈：登入送魔法石\n★ 第二彈：體力加倍"
	got := summaryOf(title, text)
	if got != "★ 第一彈：登入送魔法石\n★ 第二彈：體力加倍" {
		t.Errorf("summaryOf = %q", got)
	}
	// 開頭標點略過。
	if got := summaryOf("標題", ":：,，。、- 內容"); got != "內容" {
		t.Errorf("開頭標點應略過：%q", got)
	}
	// 標題不在開頭 → 原文照取。
	if got := summaryOf("標題", "完全不同"); got != "完全不同" {
		t.Errorf("summaryOf = %q", got)
	}
	// 超過 120 字截斷加刪節號。
	long := strings.Repeat("字", 130)
	got = summaryOf("", long)
	if utf8.RuneCountInString(got) != summaryMaxRunes+1 || !strings.HasSuffix(got, "…") {
		t.Errorf("長摘要應為 120 字＋…，實得 %d 字：%q", utf8.RuneCountInString(got), got)
	}
	// 恰好 120 字不加刪節號。
	exact := strings.Repeat("字", summaryMaxRunes)
	if got := summaryOf("", exact); got != exact {
		t.Errorf("恰好 120 字不應截斷：%d", utf8.RuneCountInString(got))
	}
	// 空內文 → 空摘要。
	if got := summaryOf("標題", ""); got != "" {
		t.Errorf("空內文摘要 = %q", got)
	}
	// 內文只有標題 → 空摘要。
	if got := summaryOf("只有標題", "只有標題"); got != "" {
		t.Errorf("只有標題摘要 = %q", got)
	}
}

func TestNormalizeImageURL(t *testing.T) {
	cases := []struct {
		raw   string
		width int
		want  string
	}{
		{"https://i2.wp.com/towerofsaviors.com/wp-content/uploads/2026/12/a.png?resize=800%2C600&ssl=1", 1200, "https://i0.wp.com/towerofsaviors.com/wp-content/uploads/2026/12/a.png?ssl=1&w=1200"},
		{"http://www.towerofsaviors.com/wp-content/uploads/b.jpg", 640, "https://i0.wp.com/towerofsaviors.com/wp-content/uploads/b.jpg?ssl=1&w=640"},
		{"https://towerofsaviors.com/wp-content/uploads/c.png", 0, "https://i0.wp.com/towerofsaviors.com/wp-content/uploads/c.png?ssl=1"},
		{"//i0.wp.com/towerofsaviors.com/x.png", 1200, "https://i0.wp.com/towerofsaviors.com/x.png?ssl=1&w=1200"},
		{"http://example.com/a.png#frag", 0, "https://example.com/a.png"},
		{"https://Example.COM:8080/A.png", 0, "https://example.com:8080/A.png"},
		{"data:image/png;base64,AAAA", 1200, ""},
		{"javascript:alert(1)", 1200, ""},
		{"/relative.png", 1200, ""},
		{"https://i0.wp.com/", 1200, ""},
		{"https://i0.wp.com", 1200, ""},
		{"", 1200, ""},
		{"   ", 1200, ""},
		{" https://example.com/x.png ", 0, "https://example.com/x.png"},
	}
	for _, c := range cases {
		if got := normalizeImageURL(c.raw, c.width); got != c.want {
			t.Errorf("normalizeImageURL(%q, %d) = %q，期望 %q", c.raw, c.width, got, c.want)
		}
	}
}

func TestCleanHref(t *testing.T) {
	cases := map[string]string{
		"https://example.com/a":     "https://example.com/a",
		"http://example.com/a?b=1":  "https://example.com/a?b=1",
		"  https://example.com/x  ": "https://example.com/x",
		"/news/1":                   "https://towerofsaviors.com/news/1",
		"//example.com/x":           "https://example.com/x",
		"mailto:a@b.com":            "mailto:a@b.com",
		"#top":                      "",
		"javascript:alert(1)":       "",
		"data:text/html,x":          "",
		"":                          "",
		"   ":                       "",
	}
	for in, want := range cases {
		if got := cleanHref(in); got != want {
			t.Errorf("cleanHref(%q) = %q，期望 %q", in, got, want)
		}
	}
}

func TestSanitizeContentDeepNestingDoesNotLoseContent(t *testing.T) {
	// x/net/html 在 open-element stack 超過 512 層時 ParseFragment 會回錯；解析前
	// 壓平深度，內文 HTML、圖片與文字都要保留。
	raw := strings.Repeat("<div>", 600) + `<p>深層內容</p><img src="https://i0.wp.com/towerofsaviors.com/wp-content/uploads/a.png"><script>alert(1)</script>` + strings.Repeat("</div>", 600)
	got := SanitizeContent(raw)
	if !strings.Contains(got.HTML, "深層內容") {
		t.Fatalf("HTML 應保留深層文字，實得 %d bytes", len(got.HTML))
	}
	if strings.Contains(got.HTML, "alert(1)") || strings.Contains(got.Text, "alert(1)") {
		t.Errorf("script 內容不應外洩：%s", got.HTML)
	}
	if got.Text != "深層內容" {
		t.Errorf("Text = %q", got.Text)
	}
	if len(got.Images) != 1 || got.Images[0] != "https://i0.wp.com/towerofsaviors.com/wp-content/uploads/a.png?ssl=1&w=1200" {
		t.Errorf("Images = %v", got.Images)
	}
	if n := strings.Count(got.HTML, "<div>"); n != maxParseDepth {
		t.Errorf("巢狀 div 應壓平到 %d 層，實得 %d", maxParseDepth, n)
	}

	// 正常淺層輸入不受影響（capNestingDepth 原樣輸出）。
	shallow := `<p>a</p><div><span>b</span></div><br>`
	if got := capNestingDepth(shallow); got != shallow {
		t.Errorf("淺層 HTML 應原樣通過：%q", got)
	}

	// 深度上限邊界：乾淨閉合的巢狀仍完整保留。
	ok := SanitizeContent(strings.Repeat("<blockquote>", 50) + "<p>引用</p>" + strings.Repeat("</blockquote>", 50))
	if !strings.Contains(ok.HTML, "<p>引用</p>") || ok.Text != "引用" {
		t.Errorf("50 層 blockquote 應正常：%q / %q", ok.HTML, ok.Text)
	}
}

func TestSanitizeContentNoNestedAnchors(t *testing.T) {
	// x/net/html 的 foster parenting 會產生 <a> 包 <a>；清理器拆掉內層 <a>，
	// 輸出必須是合法巢狀（不會被瀏覽器重解析而改變結構），且再次清理結果相同。
	raw := `<a href="https://a.example/x"><table><a href="https://b.example/y">文字</a></table></a>`
	got := SanitizeContent(raw)
	if strings.Count(got.HTML, "<a ") != 1 {
		t.Fatalf("只能有一個 <a>：%s", got.HTML)
	}
	if !strings.Contains(got.HTML, `href="https://a.example/x"`) {
		t.Errorf("外層連結應保留：%s", got.HTML)
	}
	if !strings.Contains(got.Text, "文字") {
		t.Errorf("文字應保留：%q", got.Text)
	}
	if again := SanitizeContent(got.HTML); again.HTML != got.HTML {
		t.Errorf("清理應為冪等：\n1: %s\n2: %s", got.HTML, again.HTML)
	}
	// 外層 href 無效時，內層合法連結仍保留。
	got2 := SanitizeContent(`<a href="javascript:x"><a href="https://b.example/y">字</a></a>`)
	if !strings.Contains(got2.HTML, `<a href="https://b.example/y"`) || strings.Count(got2.HTML, "<a ") != 1 {
		t.Errorf("外層無效時內層連結應保留：%s", got2.HTML)
	}
}

func TestSummaryOfInvalidUTF8DoesNotPanic(t *testing.T) {
	// 非法 UTF-8 位元組（DecodeRune 前進 1 byte）不得造成 slice out of range。
	for _, c := range []struct{ title, text string }{
		{"\xff", "\xff"},
		{"A\xff", "A\xff"},
		{"標題", "標題\xff尾"},
		{"", ""},
	} {
		func() {
			defer func() {
				if r := recover(); r != nil {
					t.Errorf("summaryOf(%q, %q) panic: %v", c.title, c.text, r)
				}
			}()
			_ = summaryOf(c.title, c.text)
		}()
	}
	if got := summaryOf("標題", "標題\n內容"); got != "內容" {
		t.Errorf("summaryOf 略過重複標題 = %q", got)
	}
}
