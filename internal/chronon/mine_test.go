package chronon_test

import (
	"testing"

	"github.com/Miku0139oao/tos-auto/internal/chronon"
	"github.com/Miku0139oao/tos-auto/internal/toolapi"
)

func learnedByNickname(t *testing.T, docs []string) map[string]chronon.LearnedNickname {
	t.Helper()
	got := chronon.Mine(docs, toolapi.TimeCardNames())
	out := make(map[string]chronon.LearnedNickname, len(got))
	for _, l := range got {
		if _, dup := out[l.Nickname]; dup {
			t.Fatalf("回傳重複簡稱 %q", l.Nickname)
		}
		if l.CardID < 1 || l.CardID > len(toolapi.TimeCardCodex) {
			t.Fatalf("簡稱 %q 的卡片編號 #%d 超出 1..68", l.Nickname, l.CardID)
		}
		if l.Score <= 0 || l.Support <= 0 {
			t.Fatalf("簡稱 %q 分數／支持數應為正：%+v", l.Nickname, l)
		}
		if len(l.Samples) == 0 {
			t.Fatalf("簡稱 %q 應附支持原文片段", l.Nickname)
		}
		out[l.Nickname] = l
	}
	return out
}

func TestMineLearnsCommunityNicknames(t *testing.T) {
	docs := []string{
		// S1 明確標籤（「時光牌編號：32司刻牌」）。
		"1.隊長編號：10942\n\n2.時光牌編號：32司刻牌\n\n3.優先度：1",
		// S2 + S3：彙整回文 rank code 59 與「59莎士比亞牌」。
		"11263火城之內 59莎士比亞牌 1排行榜\n\n11190-59-1",
		// S2 單次、結構化短行；「ZC和」由邊界字切出「沙士比亞牌」。
		"ZC和沙士比亞牌真的好強\n10579/59/3",
		// S2 單次、結構化短行、無相鄰編號（「蛾純獸2」的 2 是隊伍人數）。
		"蛾純獸2 心界牌 無新報\n\n10715-62-1",
		// S1 標籤 +「無奈」官方牌名白名單例外（#65 枷鎖之下的無奈）。
		"1.時光牌編號：65無奈牌",
		// S2 單次結構化短行 + 相鄰隊名數字不得誤配（守衛擋掉 3）。
		"蛾純獸3 重逢牌 排行\n\n10715-58-1",
		// S3 有「號」：長簡稱（8 字）照樣收。
		"57號司路域拿破崙搞基牌\n優1",
		"32號迴避牌",
		// 多段回文：中途「2969-0-1」是無牌（B=0）不影響後段 rank 47 的「阿圖牌」。
		"幻化九封，無牌\n2969-0-1\n\n[影片]\n\n奧丁咖波，阿圖牌\n11072-47-1",
		// 同一則回文的全文與段落重疊，S2 只計一次（結構化短行仍可收錄）。
		"11263/66/1打了一場50分鐘= =\n明明帶這個+100C牌是大增傷\n\n[影片]",
	}
	got := learnedByNickname(t, docs)
	want := map[string]int{
		"司刻牌":       32,
		"莎士比亞牌":     59,
		"沙士比亞牌":     59,
		"心界牌":       62,
		"無奈牌":       65,
		"重逢牌":       58,
		"司路域拿破崙搞基牌": 57,
		"迴避牌":       32,
		"阿圖牌":       47,
		"100C牌":     66,
	}
	for nick, id := range want {
		l, ok := got[nick]
		if !ok {
			t.Errorf("未學到簡稱 %q（want → #%d）", nick, id)
			continue
		}
		if l.CardID != id {
			t.Errorf("簡稱 %q 學成 #%d，want #%d", nick, l.CardID, id)
		}
	}
	// 同則回文的重疊區塊（全文＋段落）不得把 S2 重複計分。
	if l, ok := got["100C牌"]; ok && l.Support != 1 {
		t.Errorf("100C牌 support = %d，want 1（重疊區塊不得重複計分）", l.Support)
	}
	// 明確標籤與有號相鄰應有較高分數，排序在前。
	if got["司刻牌"].Score <= got["重逢牌"].Score {
		t.Errorf("司刻牌 score=%d 應高於重逢牌 score=%d", got["司刻牌"].Score, got["重逢牌"].Score)
	}
	if got["莎士比亞牌"].Score <= got["重逢牌"].Score {
		t.Errorf("莎士比亞牌 score=%d 應高於重逢牌 score=%d", got["莎士比亞牌"].Score, got["重逢牌"].Score)
	}
}

func TestMineRejectsNoise(t *testing.T) {
	docs := []string{
		// 隊伍人數 3 不是時光牌編號；同一段回文另有兩個 rank code（47、10）使 S2 不成立。
		"蛾純獸3 小狗牌 排行\n10715-32-1\n10320/47/2\n10888/10/1\n[影片]",
		// rank code B=0（無牌）與尾端 /1 不可被當成「1 非常需要零回牌」。
		"10408/0/1非常需要零回牌",
		// #19 是樓層不是牌號；「X牌是26」是說明句。
		"11244/0/1無新報\n\n#19幻司牌是26 且片已上傳(´▽｀)",
		"11071/32/1全片\n\n對了#72 奧丁波牌是32喔(´▽｀)",
		// 泛用詞「盾牌」與長句中的雜訊。
		"10320/32/1榜片\n\n又到了只能平砍的關卡了\n\n幸好沒什麼複雜的盾牌\n\n反正我可以排珠（030）",
		// 「100C牌」單獨無 rank 的回文不足以收錄。
		"10309\n100C牌\n1",
		// 否定前綴且詞幹不在官方牌名（對照：無奈牌在 #65 官方名）。
		"32號無司牌\n\n10455/32/1\n\n生存全靠無司牌",
		"1.時光牌：32 無司牌",
		// 兩個編號各半支持同一簡稱 → 歧義（最高分未達第二名的 2 倍）不收。
		"10 測試牌",
		"62 測試牌",
		// 前後數字黏在一起不是相鄰寫法。
		"63牌效益比64牌",
	}
	got := learnedByNickname(t, docs)
	for _, bad := range []string{"小狗牌", "零回牌", "幻司牌", "奧丁波牌", "盾牌", "無司牌", "測試牌", "牌效益比64牌"} {
		if l, ok := got[bad]; ok {
			t.Errorf("雜訊 %q 不應被學成簡稱（→ #%d score=%d support=%d samples=%v）",
				bad, l.CardID, l.Score, l.Support, l.Samples)
		}
	}
	if l, ok := got["100C牌"]; ok {
		t.Errorf("無 rank code 的回文不應靠單次 S2 收錄 100C牌：%+v", l)
	}
	if len(got) != 0 {
		for nick, l := range got {
			t.Errorf("預期無任何可收錄簡稱，卻學到 %q → #%d", nick, l.CardID)
		}
	}
}

func TestMineSingleS2RequiresStructuredBlock(t *testing.T) {
	// 長篇心得裡偶然提一次簡稱（無關鍵詞、區塊 > 30 字、rank code 不在開頭）不因單次 S2 收錄。
	if g := learnedByNickname(t, []string{"這關其實不難\n\n我個人習慣用莎士比亞牌來打\n\n11190-59-1"}); len(g) != 0 {
		t.Errorf("長篇單次 S2 不應收錄：%+v", g)
	}
	// 整個區塊精簡，或開頭即 rank code（可隔 [圖片] 行）才採單次 S2。
	ok := learnedByNickname(t, []string{
		"ZC和沙士比亞牌真的好強\n10579/59/3",
		"[圖片]\n11263/66/1打了一場50分鐘= =\n明明帶這個+100C牌是大增傷\n\n[影片]",
	})
	if l, exists := ok["沙士比亞牌"]; !exists || l.CardID != 59 {
		t.Errorf("精簡區塊 沙士比亞牌 = %+v exists=%v，want #59", l, exists)
	}
	if l, exists := ok["100C牌"]; !exists || l.CardID != 66 {
		t.Errorf("開頭 rank code 區塊 100C牌 = %+v exists=%v，want #66", l, exists)
	}
}

func TestMineIgnoresDatesAsRankCodes(t *testing.T) {
	// 日期寫法不可當 rank code，也不可抑制真正的 S3。
	got := learnedByNickname(t, []string{
		"2024/12/18 帶莎士比亞牌好強",
		"2024-12-18 更新\n\n11190-59-1 莎士比亞牌好強",
	})
	if l, ok := got["莎士比亞牌"]; !ok || l.CardID != 59 {
		t.Fatalf("莎士比亞牌 = %+v ok=%v，want #59（日期不可當 rank code）", l, ok)
	}
	for nick, l := range got {
		if l.CardID == 12 {
			t.Errorf("%q 被學成日期月份 #12", nick)
		}
	}
	// 只有 S3 的日期回文仍可收錄（不會多出 #12 造成歧義）。
	only := learnedByNickname(t, []string{"2024-12-18 更新\n59莎士比亞牌真的很強"})
	if l, ok := only["莎士比亞牌"]; !ok || l.CardID != 59 {
		t.Fatalf("只有 S3 的日期回文：莎士比亞牌 = %+v ok=%v，want #59", l, ok)
	}
}

func TestMineLabelStopsAtBoundaries(t *testing.T) {
	got := learnedByNickname(t, []string{
		"時光牌：32 和莎士比亞牌都好用",
		"時光牌：32 但是司刻牌真的好強",
		"時光牌：32，迴避牌",
		"時光牌：32 司刻牌的莎士比亞牌",
	})
	for _, want := range []struct {
		nick string
		card int
	}{{"莎士比亞牌", 32}, {"司刻牌", 32}, {"迴避牌", 32}} {
		if l, ok := got[want.nick]; !ok || l.CardID != want.card {
			t.Errorf("%s = %+v ok=%v，want #%d", want.nick, l, ok, want.card)
		}
	}
	for _, bad := range []string{"和莎士比亞牌", "但是司刻牌", "司刻牌的莎士比亞牌"} {
		if l, ok := got[bad]; ok {
			t.Errorf("S1 標籤不應跨邊界字／第二個「牌」抓出假簡稱 %q：%+v", bad, l)
		}
	}
	// 標籤不可跨行取值。
	if g := learnedByNickname(t, []string{"時光牌：32\n\n莎士比亞牌真的超強"}); len(g) != 0 {
		t.Fatalf("跨行標籤應無候選，got %+v", g)
	}
}

func TestMineRejectsQuestionWordsAndGuardedNumbers(t *testing.T) {
	got := learnedByNickname(t, []string{
		"請問帶什麼牌比較好\n10579/59/3",
		"10579/59/3 要帶哪種牌比較好",
		"我這牌打起來滿穩的\n10579/59/3",
		"1.時光牌：32 不是牌",
		"11071/32/1全片\n\n對了 32 奧丁波牌是３２喔",
		"第 57號迴避牌\n優1",
		"樓層 # 19幻司牌真的很強",
		"＃19幻司牌真的很強",
	})
	if len(got) != 0 {
		for nick, l := range got {
			t.Errorf("雜訊 %q 不應被學成簡稱：%+v", nick, l)
		}
	}
	// 問句雜訊不能擠掉真正的候選。
	ok := learnedByNickname(t, []string{"請問帶什麼牌比較好莎士比亞牌\n10579/59/3"})
	if l, exists := ok["莎士比亞牌"]; !exists || l.CardID != 59 || l.Score != 4 {
		t.Errorf("莎士比亞牌 = %+v exists=%v，want #59 score 4（S2）", l, exists)
	}
}

func TestMineNormalizesFullwidth(t *testing.T) {
	got := learnedByNickname(t, []string{
		"時光牌：３２司刻牌",
		"32　迴避牌",
	})
	if l, ok := got["司刻牌"]; !ok || l.CardID != 32 || l.Score < 6 {
		t.Errorf("司刻牌 = %+v ok=%v，want #32 score>=6", l, ok)
	}
	if l, ok := got["迴避牌"]; !ok || l.CardID != 32 {
		t.Errorf("迴避牌 = %+v ok=%v，want #32", l, ok)
	}
}

func TestMineLearnsNapoleonAndRappNicknames(t *testing.T) {
	got := learnedByNickname(t, []string{
		"57號拿破崙牌\n優1",
		"1.時光牌編號：26拉普牌",
		"32號無畏牌\n\n10455/32/1",
	})
	if l, ok := got["拿破崙牌"]; !ok || l.CardID != 57 {
		t.Errorf("拿破崙牌 = %+v ok=%v，want #57", l, ok)
	}
	if l, ok := got["拉普牌"]; !ok || l.CardID != 26 {
		t.Errorf("拉普牌 = %+v ok=%v，want #26", l, ok)
	}
	// 官方牌名白名單只看該編號自己的牌名：「無畏」在 #41 無畏航路，不能讓 #32 的無畏牌過關。
	if l, ok := got["無畏牌"]; ok {
		t.Errorf("無畏牌 不應被學成 #%d：%+v", l.CardID, l)
	}
}

func TestMineDoesNotTruncateLongTokens(t *testing.T) {
	got := learnedByNickname(t, []string{
		"57 阿一二三四五六七八九十牌\n11190-57-1",
		"11190-12-1 和一二三四五六七八九牌",
	})
	for _, bad := range []string{"三四五六七八九十牌", "二三四五六七八九牌", "阿一二三四五六七八九十牌"} {
		if l, ok := got[bad]; ok {
			t.Errorf("長詞後綴／超長詞不應被當簡稱 %q：%+v", bad, l)
		}
	}
	// 邊界字「和」之後的完整 9 字詞幹仍可收（長度上限 10 含「牌」）。
	if l, ok := got["一二三四五六七八九牌"]; !ok || l.CardID != 12 {
		t.Errorf("9 字詞幹 = %+v ok=%v，want #12", l, ok)
	}
}

func TestMineRequiresOfficialNames(t *testing.T) {
	if got := chronon.Mine([]string{"1.時光牌編號：65無奈牌"}, nil); len(got) != 0 {
		t.Fatalf("沒有官方牌名時應無法把關而回空，got %+v", got)
	}
}

func TestMineDeterministic(t *testing.T) {
	docs := []string{
		"32號迴避牌",
		"59莎士比亞牌",
		"1.時光牌編號：65無奈牌",
	}
	first := chronon.Mine(docs, toolapi.TimeCardNames())
	for i := 0; i < 5; i++ {
		again := chronon.Mine(docs, toolapi.TimeCardNames())
		if len(again) != len(first) {
			t.Fatalf("第 %d 次結果長度不同：%d vs %d", i, len(again), len(first))
		}
		for j := range again {
			if again[j].Nickname != first[j].Nickname || again[j].CardID != first[j].CardID ||
				again[j].Score != first[j].Score || again[j].Support != first[j].Support {
				t.Fatalf("第 %d 次排序／內容不穩定：[%d] %+v vs %+v", i, j, again[j], first[j])
			}
		}
	}
}
