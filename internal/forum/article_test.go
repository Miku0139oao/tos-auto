package forum

import (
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
