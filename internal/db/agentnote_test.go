package db

import (
	"strings"
	"testing"
)

func TestSaveAgentNoteAndDedupe(t *testing.T) {
	d := testDB(t)
	id, err := d.SaveAgentNote(AgentNote{Kind: "術語", Key: "拼圖盾", Text: "玩家統稱，官方名為指定形狀盾", Source: "巴哈討論串 1"})
	if err != nil || id <= 0 {
		t.Fatalf("SaveAgentNote: id=%d err=%v", id, err)
	}
	// 同 kind+key+text 去重：回同一筆，更新來源與狀態。
	id2, err := d.SaveAgentNote(AgentNote{Kind: "術語", Key: "拼圖盾", Text: "玩家統稱，官方名為指定形狀盾", Source: "使用者口述", Status: "confirmed"})
	if err != nil || id2 != id {
		t.Fatalf("去重失敗：id=%d id2=%d err=%v", id, id2, err)
	}
	notes, err := d.SearchAgentNotes("指定形狀盾", "", 10)
	if err != nil || len(notes) != 1 {
		t.Fatalf("SearchAgentNotes: %v %+v", err, notes)
	}
	if notes[0].Status != "confirmed" || notes[0].Source != "使用者口述" {
		t.Fatalf("去重後內容不符：%+v", notes[0])
	}
	// 空內容應回錯。
	if _, err := d.SaveAgentNote(AgentNote{Text: "   "}); err == nil {
		t.Fatalf("空白內容應回錯")
	}
	// 預設分類為其他。
	id3, err := d.SaveAgentNote(AgentNote{Text: "未分類筆記"})
	if err != nil {
		t.Fatalf("SaveAgentNote(預設分類): %v", err)
	}
	notes, _ = d.SearchAgentNotes("未分類", "其他", 10)
	if len(notes) != 1 || notes[0].ID != id3 {
		t.Fatalf("預設分類不符：%+v", notes)
	}
}

func TestSaveAgentNoteConfirmedAutoSource(t *testing.T) {
	d := testDB(t)
	if _, err := d.SaveAgentNote(AgentNote{Key: "11201", Text: "以司波深雪作隊長＋魔法科戰友才觸發", Status: "confirmed"}); err != nil {
		t.Fatalf("SaveAgentNote: %v", err)
	}
	notes, _ := d.SearchAgentNotes("11201", "", 10)
	if len(notes) != 1 || !strings.HasPrefix(notes[0].Source, "使用者確認 ") {
		t.Fatalf("confirmed 應自動補來源日期：%+v", notes)
	}
}

func TestUpdateAgentNoteByID(t *testing.T) {
	d := testDB(t)
	id, err := d.SaveAgentNote(AgentNote{Kind: "機制", Text: "舊內容"})
	if err != nil {
		t.Fatalf("SaveAgentNote: %v", err)
	}
	if _, err := d.SaveAgentNote(AgentNote{ID: id, Kind: "機制", Text: "新內容"}); err != nil {
		t.Fatalf("更新: %v", err)
	}
	if notes, _ := d.SearchAgentNotes("新內容", "", 10); len(notes) != 1 || notes[0].ID != id {
		t.Fatalf("更新後查詢不符：%+v", notes)
	}
	if _, err := d.SaveAgentNote(AgentNote{ID: 999999, Text: "x"}); err == nil {
		t.Fatalf("更新不存在的筆記應回錯")
	}
}

func TestAgentNotesForCard(t *testing.T) {
	d := testDB(t)
	must := func(n AgentNote) {
		t.Helper()
		if _, err := d.SaveAgentNote(n); err != nil {
			t.Fatalf("SaveAgentNote: %v", err)
		}
	}
	must(AgentNote{Kind: "隊伍", Key: "11201", Text: "key 以卡號"})
	must(AgentNote{Kind: "隊伍", Key: "", Ref: "11201,2999", Text: "ref 含卡號"})
	must(AgentNote{Kind: "隊伍", Key: "", Ref: "112011", Text: "相近卡號不該中"})
	must(AgentNote{Kind: "機制", Key: "司波深雪", Text: "key 以卡名"})
	notes, err := d.AgentNotesForCard(11201, "", 10)
	if err != nil || len(notes) != 2 {
		t.Fatalf("以卡號附掛：%v %+v", err, notes)
	}
	notes, err = d.AgentNotesForCard(11201, "司波深雪", 10)
	if err != nil || len(notes) != 3 {
		t.Fatalf("以卡名附掛：%v %+v", err, notes)
	}
	// confirmed 優先於 unverified。
	must(AgentNote{Kind: "隊伍", Key: "11201", Text: "已確認", Status: "confirmed"})
	notes, _ = d.AgentNotesForCard(11201, "", 10)
	if len(notes) == 0 || notes[0].Status != "confirmed" {
		t.Fatalf("confirmed 應排最前：%+v", notes)
	}
}

func TestIncrementAgentNoteHits(t *testing.T) {
	d := testDB(t)
	id, _ := d.SaveAgentNote(AgentNote{Text: "計次"})
	if err := d.IncrementAgentNoteHits([]int{id}); err != nil {
		t.Fatalf("IncrementAgentNoteHits: %v", err)
	}
	notes, _ := d.SearchAgentNotes("計次", "", 10)
	if len(notes) != 1 || notes[0].Hits != 1 {
		t.Fatalf("hits 不符：%+v", notes)
	}
	if err := d.IncrementAgentNoteHits(nil); err != nil {
		t.Fatalf("空清單應 no-op：%v", err)
	}
}

// TestNoteProposalFlow 驗證投稿共用層（v21）：投稿／撤回限本人、管理員採納進共享層
// 並記錄原擁有者、可還原；退回與跨使用者操作被拒。
func TestNoteProposalFlow(t *testing.T) {
	d := testDB(t)
	mine, err := d.SaveAgentNoteFor(7, AgentNote{Kind: "機制", Key: "拼圖盾", Text: "指定形狀盾的俗稱", Status: "confirmed"})
	if err != nil {
		t.Fatalf("建立 alice 筆記: %v", err)
	}
	other, err := d.SaveAgentNoteFor(8, AgentNote{Kind: "機制", Text: "bob 的私人筆記"})
	if err != nil {
		t.Fatalf("建立 bob 筆記: %v", err)
	}
	shared, err := d.SaveAgentNote(AgentNote{Text: "原生共用筆記"})
	if err != nil {
		t.Fatalf("建立共用筆記: %v", err)
	}

	// 只能投稿自己的私人筆記；共享層不可投稿。
	if err := d.ProposeNote(7, other); err == nil {
		t.Fatal("投稿別人的筆記應失敗")
	}
	if err := d.ProposeNote(7, shared); err == nil {
		t.Fatal("投稿共享層筆記應失敗")
	}
	if err := d.ProposeNote(7, mine); err != nil {
		t.Fatalf("投稿自己的筆記: %v", err)
	}
	list, err := d.ListNoteProposals(10)
	if err != nil || len(list) != 1 {
		t.Fatalf("ListNoteProposals: %v %+v", err, list)
	}
	if p := list[0]; p.ID != mine || p.UserID != 7 || p.ProposedAt == "" {
		t.Fatalf("投稿內容不符：%+v", p)
	}
	if n, err := d.ProposalsPending(); err != nil || n != 1 {
		t.Fatalf("ProposalsPending = %d, %v", n, err)
	}

	// 撤回：只能撤回自己的，撤回後不再出現在待審核。
	if err := d.WithdrawProposal(8, mine); err == nil {
		t.Fatal("撤回別人的投稿應失敗")
	}
	if err := d.WithdrawProposal(7, mine); err != nil {
		t.Fatalf("撤回投稿: %v", err)
	}
	if list, _ := d.ListNoteProposals(10); len(list) != 0 {
		t.Fatalf("撤回後仍有投稿：%+v", list)
	}

	// 採納：非待審核不可採納；成功後搬進共享層並記錄原擁有者。
	if err := d.ProposeNote(7, mine); err != nil {
		t.Fatalf("重新投稿: %v", err)
	}
	if _, err := d.AdoptProposal(other); err == nil {
		t.Fatal("採納未投稿的筆記應失敗")
	}
	owner, err := d.AdoptProposal(mine)
	if err != nil || owner != 7 {
		t.Fatalf("AdoptProposal: owner=%d err=%v", owner, err)
	}
	if list, _ := d.ListNoteProposals(10); len(list) != 0 {
		t.Fatalf("採納後仍有待審核：%+v", list)
	}
	adopted, err := d.ListAdoptedNotes(10)
	if err != nil || len(adopted) != 1 {
		t.Fatalf("ListAdoptedNotes: %v %+v", err, adopted)
	}
	if a := adopted[0]; a.ID != mine || a.OwnerID != 7 || a.PromotedAt == "" {
		t.Fatalf("已採納內容不符：%+v", a)
	}
	if cnt, _, _ := d.NoteUsageFor(7); cnt != 0 {
		t.Fatalf("採納後 alice 私人筆記應為 0，得 %d", cnt)
	}

	// 還原：回到原擁有者的私人筆記，且不再是「來自使用者」的共用筆記。
	if err := d.DemoteNote(mine); err != nil {
		t.Fatalf("DemoteNote: %v", err)
	}
	if cnt, _, _ := d.NoteUsageFor(7); cnt != 1 {
		t.Fatalf("還原後 alice 私人筆記應為 1，得 %d", cnt)
	}
	if adopted, _ := d.ListAdoptedNotes(10); len(adopted) != 0 {
		t.Fatalf("還原後不應列在已採納：%+v", adopted)
	}

	// 退回：清標記，筆記維持私人；重複退回回錯。
	if err := d.ProposeNote(8, other); err != nil {
		t.Fatalf("bob 投稿: %v", err)
	}
	if err := d.RejectProposal(other); err != nil {
		t.Fatalf("RejectProposal: %v", err)
	}
	if err := d.RejectProposal(other); err == nil {
		t.Fatal("重複退回應失敗")
	}
	if cnt, _, _ := d.NoteUsageFor(8); cnt != 1 {
		t.Fatalf("退回後 bob 私人筆記應為 1，得 %d", cnt)
	}
}

// TestProposedAtInQueries 確認 proposed_at 會隨一般筆記查詢回傳（撤回/審核狀態顯示用）。
func TestProposedAtInQueries(t *testing.T) {
	d := testDB(t)
	id, err := d.SaveAgentNoteFor(9, AgentNote{Kind: "術語", Text: "測試投稿狀態"})
	if err != nil {
		t.Fatalf("SaveAgentNoteFor: %v", err)
	}
	if err := d.ProposeNote(9, id); err != nil {
		t.Fatalf("ProposeNote: %v", err)
	}
	notes, err := d.ListAgentNotesFor(9, "", "", 10, 0)
	if err != nil || len(notes) != 1 {
		t.Fatalf("ListAgentNotesFor: %v %+v", err, notes)
	}
	if notes[0].ProposedAt == "" {
		t.Fatal("查詢結果應帶 proposed_at")
	}
}

// TestSystemSharedNotesListAndDelete 確認系統／直寫共用筆記（user_id=0 且 origin_user_id IS NULL）
// 可被列出與安全刪除，且不會混入或誤刪私人筆記與使用者投稿採納筆記。
func TestSystemSharedNotesListAndDelete(t *testing.T) {
	d := testDB(t)
	res, err := d.SeedBaselineNotes()
	if err != nil || res.Written == 0 {
		t.Fatalf("SeedBaselineNotes: %+v err=%v", res, err)
	}
	privID, err := d.SaveAgentNoteFor(5, AgentNote{Kind: "機制", Text: "私人筆記不應進系統共用清單"})
	if err != nil {
		t.Fatalf("SaveAgentNoteFor: %v", err)
	}
	adoptedPrivID, err := d.SaveAgentNoteFor(5, AgentNote{Kind: "機制", Text: "投稿後採納進共用層的筆記"})
	if err != nil {
		t.Fatalf("SaveAgentNoteFor: %v", err)
	}
	if err := d.ProposeNote(5, adoptedPrivID); err != nil {
		t.Fatalf("ProposeNote: %v", err)
	}
	if _, err := d.AdoptProposal(adoptedPrivID); err != nil {
		t.Fatalf("AdoptProposal: %v", err)
	}

	shared, err := d.ListSystemSharedNotes(200)
	if err != nil {
		t.Fatalf("ListSystemSharedNotes: %v", err)
	}
	if len(shared) != res.Total {
		t.Fatalf("ListSystemSharedNotes 數量 = %d，期望 %d", len(shared), res.Total)
	}
	if err := d.DeleteSystemSharedNote(privID); err == nil {
		t.Fatal("DeleteSystemSharedNote 不應刪除私人筆記")
	}
	if err := d.DeleteSystemSharedNote(adoptedPrivID); err == nil {
		t.Fatal("DeleteSystemSharedNote 不應刪除來自使用者的共用筆記")
	}
	targetID := shared[0].ID
	if err := d.DeleteSystemSharedNote(targetID); err != nil {
		t.Fatalf("DeleteSystemSharedNote(%d): %v", targetID, err)
	}
	after, err := d.ListSystemSharedNotes(200)
	if err != nil || len(after) != res.Total-1 {
		t.Fatalf("刪除後剩餘 = %d (err=%v)，期望 %d", len(after), err, res.Total-1)
	}
}

// TestBaselineNotesIncludeRustAndRankSemantics 確認使用者確認的鏽化值通則與
// 極限通關彙整計數口徑（投稿筆數≠熱度）已納入共用基準筆記。
func TestBaselineNotesIncludeRustAndRankSemantics(t *testing.T) {
	byKey := map[string]AgentNote{}
	for _, n := range BaselineKnowledgeNotes() {
		byKey[n.Key] = n
	}
	rust, ok := byKey["鏽化值（場景技）"]
	if !ok || rust.Status != "confirmed" || !strings.Contains(rust.Source, "使用者確認 2026-12-15") {
		t.Fatalf("缺少鏽化值共用筆記或狀態非 confirmed：%+v", rust)
	}
	for _, want := range []string{"場景技", "每次發動主動技後累積", "全隊攻擊力變為 0", "召喚師死亡後清空", "無視鏽化值", "11055", "曼陀羅", "不必當隊長", "萬千心界", "2026/11/30～12/6", "+50%"} {
		if !strings.Contains(rust.Text, want) {
			t.Errorf("鏽化值筆記缺少 %q", want)
		}
	}
	rank, ok := byKey["極限通關彙整計數口徑"]
	if !ok || rank.Status != "confirmed" || !strings.Contains(rank.Source, "使用者確認 2026-12-15") {
		t.Fatalf("缺少極限通關計數口徑筆記或狀態非 confirmed：%+v", rank)
	}
	for _, want := range []string{"#732323 首樓", "同一隊長（相同分組）在同一優先度下只會有 1 組紀錄", "少於", "綠谷 6 卡", "優先1＝排行榜截圖", "單隊長", "雙隊長", "頭尾相同 ID", "獨立隊長", "不參與全通統計及隊員統計", "0 石論", "祝福魔女", "流光災厄級", "[切換條件]", "不等於卡片熱度或使用人數", "不可據此判定全遊戲熱門／冷門", "幾乎沒人用"} {
		if !strings.Contains(rank.Text, want) {
			t.Errorf("極限通關計數口徑筆記缺少 %q", want)
		}
	}
}

// TestSeedBaselineNotesUpgradesStaleTextInPlace 確認修訂基準筆記文案後重跑 SeedBaselineNotes
// 會就地更新同 key 的系統共用筆記（保留 id 與 hits），不會產生重複列。
func TestSeedBaselineNotesUpgradesStaleTextInPlace(t *testing.T) {
	d := testDB(t)
	res1, err := d.SeedBaselineNotes()
	if err != nil || res1.Written != res1.Total {
		t.Fatalf("首次 SeedBaselineNotes: %+v err=%v", res1, err)
	}
	var origID int
	if err := d.SQL().QueryRow(`SELECT id FROM agent_notes WHERE user_id = 0 AND origin_user_id IS NULL AND kind = '機制' AND key = '時崎狂三 十二之彈 100%消耗'`).Scan(&origID); err != nil {
		t.Fatalf("查詢原始筆記 id: %v", err)
	}
	if _, err := d.SQL().Exec(`UPDATE agent_notes SET text = '舊含糊版本', hits = 7 WHERE id = ?`, origID); err != nil {
		t.Fatalf("模擬舊版文案: %v", err)
	}
	// 同 key 另塞一筆系統重複舊列，也應被自動收斂。
	if _, err := d.SQL().Exec(`INSERT INTO agent_notes(user_id, origin_user_id, kind, key, text, status) VALUES(0, NULL, '機制', '時崎狂三 十二之彈 100%消耗', '重複舊列', 'confirmed')`); err != nil {
		t.Fatalf("插入重複舊列: %v", err)
	}

	res2, err := d.SeedBaselineNotes()
	if err != nil || res2.Written != res2.Total {
		t.Fatalf("重跑 SeedBaselineNotes: %+v err=%v", res2, err)
	}
	shared, err := d.ListSystemSharedNotes(200)
	if err != nil {
		t.Fatalf("ListSystemSharedNotes: %v", err)
	}
	if len(shared) != res2.Total {
		t.Fatalf("修訂後系統共用筆記總數 = %d，期望 %d（不應累積重複列）", len(shared), res2.Total)
	}
	var updatedID, hits int
	var updatedText string
	if err := d.SQL().QueryRow(`SELECT id, hits, text FROM agent_notes WHERE user_id = 0 AND origin_user_id IS NULL AND kind = '機制' AND key = '時崎狂三 十二之彈 100%消耗'`).Scan(&updatedID, &hits, &updatedText); err != nil {
		t.Fatalf("查詢更新後筆記: %v", err)
	}
	if updatedID != origID || hits != 7 {
		t.Fatalf("期望保留原 id=%d 與 hits=7，實際 id=%d hits=%d", origID, updatedID, hits)
	}
	for _, want := range []string{"含施放者本身", "共 3 張", "自身除外"} {
		if !strings.Contains(updatedText, want) {
			t.Fatalf("更新後筆記缺少 %q: %s", want, updatedText)
		}
	}
}
