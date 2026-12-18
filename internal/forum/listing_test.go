package forum

import (
	"strings"
	"testing"
)

// 手機版列表樣本：置頂、一般文章、廣告與不同子板／類型。
const listingFixture = `<ul class="hala_blist"><li>
<a id="snA_720791" href="C.php?bsn=23805&snA=720791&bpage=1&ltype=">
<p class="blist1">--<span class="blist-better">642</span></p>
<div>
<h4>【密技】全新「神魔之塔資訊站」上線！[關卡資訊 | 轉珠模擬器]</h4>
<p class="blist2">
<span class="b-pin"><i class="fa fa-arrow-up"></i>置頂</span>
<span>2025-02-09 18:20・綜合討論</span>
<span><i class="fa fa-commenting"></i>49</span>
</p>
</div>
</a>
</li>
<li class="ad-native" id="div-gpt-ad-1519980794729-0"></li>
<li>
<a id="snA_732394" href="C.php?bsn=23805&snA=732394&bpage=1&ltype=">
<p class="blist1">攻略<span class="blist-good">70</span></p>
<div>
<h4>精靈攻略活動 心動之約 行動解答</h4>
<p class="blist2">
<span>58 分前・攻略心得</span>
<span><i class="fa fa-commenting"></i>27</span>
</p>
</div>
</a>
</li>
<li>
<a id="snA_732370" href="C.php?bsn=23805&snA=732370&bpage=1&ltype=">
<p class="blist1">討論<span class="blist-better">222</span></p>
<div>
<h4>#150『為歌姬獻上喝采』地獄級 通關隊長彙整</h4>
<p class="blist2">
<span>26 分前・綜合討論</span>
<span><i class="fa fa-commenting"></i>151</span>
</p>
</div>
</a>
</li></ul><!--PARA-->bsn=23805&subbsn=0&ltype=&page=1`

func TestParseListing(t *testing.T) {
	refs := ParseListing(listingFixture)
	if len(refs) != 3 {
		t.Fatalf("refs = %d，預期 3（廣告列不計）", len(refs))
	}
	first := refs[0]
	if first.ID != 720791 || first.Pinned != true || first.GP != 642 || first.Replies != 49 {
		t.Fatalf("置頂列解析不符：%+v", first)
	}
	if first.Title != "【密技】全新「神魔之塔資訊站」上線！[關卡資訊 | 轉珠模擬器]" {
		t.Fatalf("標題 = %q", first.Title)
	}
	if first.Type != "" {
		t.Fatalf("置頂列 blist1 為 --，Type 應為空：%q", first.Type)
	}
	if first.SubBoard != "綜合討論" || first.Date != "2025-02-09 18:20" {
		t.Fatalf("子板／時間 = %q / %q", first.SubBoard, first.Date)
	}
	second := refs[1]
	if second.Type != "攻略" || second.GP != 70 || second.Pinned {
		t.Fatalf("攻略列解析不符：%+v", second)
	}
	if second.SubBoard != "攻略心得" || second.Date != "58 分前" {
		t.Fatalf("子板／相對時間 = %q / %q", second.SubBoard, second.Date)
	}
	if !strings.Contains(second.URL, "snA=732394") {
		t.Fatalf("URL = %q", second.URL)
	}
}

func TestParseListingSkipsMalformed(t *testing.T) {
	fixture := `<a id="snA_1" href="#"><p class="blist1">討論</p><div></div></a>` +
		`<a id="snA_2" href="#"><p class="blist1">討論</p><div><h4>正常</h4></div></a>`
	refs := ParseListing(fixture)
	if len(refs) != 1 || refs[0].ID != 2 {
		t.Fatalf("refs = %+v，預期只留 snA_2", refs)
	}
}
