package httpapi

import (
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Miku0139oao/tos-auto/internal/db"
)

// TestNoteProposalPipeline：所有使用者都能投稿共用層，管理員在 /admin/notes 採納／退回／還原；
// 非管理員不得進審核頁；每個操作都寫稽核。
func TestNoteProposalPipeline(t *testing.T) {
	e := newTestEnv(t, nil)
	alice := mustUser(t, e.auth, "alice", "user")
	admin := mustUser(t, e.auth, "rootadmin", "admin")
	const text = "玩家對「指定形狀盾」的俗稱是拼圖盾，官方名稱不同。"
	noteID, err := e.db.SaveAgentNoteFor(alice.ID, db.AgentNote{
		Kind: "機制", Key: "拼圖盾", Text: text, Source: "巴哈討論串 42", Status: "confirmed",
	})
	if err != nil {
		t.Fatalf("SaveAgentNoteFor: %v", err)
	}
	idStr := strconv.Itoa(noteID)

	// alice 投稿自己的私人筆記。
	loginAs(t, e, alice)
	e.get(t, "/account/notes").Body.Close()
	r := e.postForm(t, "/account/notes", url.Values{
		"csrf": {e.csrf(t)}, "action": {"propose"}, "id": {idStr},
	})
	body := bodyOf(t, r)
	if r.StatusCode != 200 || !strings.Contains(body, "已投稿到共用知識層") {
		t.Fatalf("投稿後頁面 = %d：%s", r.StatusCode, trunc(body, 400))
	}
	if !strings.Contains(body, "投稿待審核") || !strings.Contains(body, "撤回投稿") {
		t.Fatalf("投稿後應顯示待審核與撤回按鈕：%s", trunc(body, 600))
	}

	// 非管理員不得進審核頁，也不得對投稿動作。
	if r := e.get(t, "/admin/notes"); r.StatusCode != 404 {
		bodyOf(t, r)
		t.Fatalf("非管理員 GET /admin/notes = %d，期望 404", r.StatusCode)
	}
	if r := e.postForm(t, "/admin/notes/"+idStr, url.Values{"csrf": {e.csrf(t)}, "action": {"adopt"}}); r.StatusCode != 404 {
		bodyOf(t, r)
		t.Fatalf("非管理員 POST /admin/notes/{id} = %d，期望 404", r.StatusCode)
	}

	// 撤回投稿：維持私人，可再次投稿。
	r = e.postForm(t, "/account/notes", url.Values{
		"csrf": {e.csrf(t)}, "action": {"withdraw"}, "id": {idStr},
	})
	body = bodyOf(t, r)
	if !strings.Contains(body, "已撤回投稿") || !strings.Contains(body, "投稿共用") {
		t.Fatalf("撤回後頁面應含撤回成功與投稿按鈕：%s", trunc(body, 600))
	}
	if props, _ := e.db.ListNoteProposals(10); len(props) != 0 {
		t.Fatalf("撤回後仍有投稿：%+v", props)
	}
	e.postForm(t, "/account/notes", url.Values{
		"csrf": {e.csrf(t)}, "action": {"propose"}, "id": {idStr},
	}).Body.Close()

	// 管理員審核頁看得到投稿者與內容。
	loginAs(t, e, admin)
	r = e.get(t, "/admin/notes")
	body = bodyOf(t, r)
	if r.StatusCode != 200 || !strings.Contains(body, "共用筆記審核") {
		t.Fatalf("GET /admin/notes = %d：%s", r.StatusCode, trunc(body, 300))
	}
	if !strings.Contains(body, "@alice") || !strings.Contains(body, text) || !strings.Contains(body, "採納到共用層") {
		t.Fatalf("審核頁缺少投稿資訊：%s", trunc(body, 800))
	}

	// 採納：進共享層、不再計入 alice 私人筆記；稽核記 note:adopt。
	r = e.postForm(t, "/admin/notes/"+idStr, url.Values{
		"csrf": {e.csrf(t)}, "action": {"adopt"},
	})
	body = bodyOf(t, r)
	if !strings.Contains(body, "已採納投稿") {
		t.Fatalf("採納後頁面：%s", trunc(body, 400))
	}
	if adopted, err := e.db.ListAdoptedNotes(10); err != nil || len(adopted) != 1 || adopted[0].OwnerID != alice.ID {
		t.Fatalf("ListAdoptedNotes: %v %+v", err, adopted)
	}
	if cnt, _, _ := e.db.NoteUsageFor(alice.ID); cnt != 0 {
		t.Fatalf("採納後 alice 私人筆記應為 0，得 %d", cnt)
	}
	e.srv.usage.Flush()
	logs, err := e.db.ListUserLogsFiltered(admin.ID, "admin", "", "", "", time.Time{}, time.Time{}, 0, 100)
	if err != nil {
		t.Fatalf("稽核查詢: %v", err)
	}
	auditOK := false
	for _, l := range logs {
		if l.Action == "note:adopt" && strings.Contains(l.Detail, "owner="+strconv.FormatInt(alice.ID, 10)) {
			auditOK = true
		}
	}
	if !auditOK {
		t.Fatalf("缺少 note:adopt 稽核：%+v", logs)
	}

	// 還原：退回原作者的私人筆記。
	r = e.postForm(t, "/admin/notes/"+idStr, url.Values{
		"csrf": {e.csrf(t)}, "action": {"demote"},
	})
	body = bodyOf(t, r)
	if !strings.Contains(body, "已將筆記還原給原作者") {
		t.Fatalf("還原後頁面：%s", trunc(body, 400))
	}
	if cnt, _, _ := e.db.NoteUsageFor(alice.ID); cnt != 1 {
		t.Fatalf("還原後 alice 私人筆記應為 1，得 %d", cnt)
	}

	// 退回：清投稿標記、筆記維持私人。
	loginAs(t, e, alice)
	e.postForm(t, "/account/notes", url.Values{
		"csrf": {e.csrf(t)}, "action": {"propose"}, "id": {idStr},
	}).Body.Close()
	loginAs(t, e, admin)
	r = e.postForm(t, "/admin/notes/"+idStr, url.Values{
		"csrf": {e.csrf(t)}, "action": {"reject"},
	})
	body = bodyOf(t, r)
	if !strings.Contains(body, "已退回投稿") {
		t.Fatalf("退回後頁面：%s", trunc(body, 400))
	}
	if props, _ := e.db.ListNoteProposals(10); len(props) != 0 {
		t.Fatalf("退回後仍有投稿：%+v", props)
	}
	if cnt, _, _ := e.db.NoteUsageFor(alice.ID); cnt != 1 {
		t.Fatalf("退回後 alice 私人筆記應為 1，得 %d", cnt)
	}
}

// TestAccountNoteProposeRejectsForeign：不能投稿別人的筆記（DB 層擋、HTTP 回 err=propose）。
func TestAccountNoteProposeRejectsForeign(t *testing.T) {
	e := newTestEnv(t, nil)
	alice := mustUser(t, e.auth, "alice", "user")
	bob := mustUser(t, e.auth, "bob", "user")
	bobsNote, err := e.db.SaveAgentNoteFor(bob.ID, db.AgentNote{Kind: "機制", Text: "bob 的私人筆記"})
	if err != nil {
		t.Fatalf("SaveAgentNoteFor: %v", err)
	}
	loginAs(t, e, alice)
	e.get(t, "/account/notes").Body.Close()
	r := e.postForm(t, "/account/notes", url.Values{
		"csrf": {e.csrf(t)}, "action": {"propose"}, "id": {strconv.Itoa(bobsNote)},
	})
	body := bodyOf(t, r)
	if !strings.Contains(body, "無法投稿這則筆記") {
		t.Fatalf("跨使用者投稿應顯示錯誤：%s", trunc(body, 400))
	}
	if props, _ := e.db.ListNoteProposals(10); len(props) != 0 {
		t.Fatalf("跨使用者投稿不應成立：%+v", props)
	}
}

// TestAdminNotesShowsSystemSharedNotes 確認 seed-notes 預置或直寫共用筆記（user_id=0、origin_user_id IS NULL）
// 會顯示在 /admin/notes，非管理員仍得 404，管理員可安全刪除並寫入稽核。
func TestAdminNotesShowsSystemSharedNotes(t *testing.T) {
	e := newTestEnv(t, nil)
	admin := mustUser(t, e.auth, "rootadmin", "admin")
	alice := mustUser(t, e.auth, "alice", "user")

	res, err := e.db.SeedBaselineNotes()
	if err != nil || res.Written == 0 {
		t.Fatalf("SeedBaselineNotes: %+v err=%v", res, err)
	}
	aliceNoteID, err := e.db.SaveAgentNoteFor(alice.ID, db.AgentNote{Kind: "機制", Text: "alice 的私人筆記不該被 admin 刪除"})
	if err != nil {
		t.Fatalf("SaveAgentNoteFor: %v", err)
	}

	loginAs(t, e, alice)
	if r := e.get(t, "/admin/notes"); r.StatusCode != 404 {
		bodyOf(t, r)
		t.Fatalf("非管理員 GET /admin/notes = %d，期望 404", r.StatusCode)
	}

	loginAs(t, e, admin)
	r := e.get(t, "/admin/notes")
	body := bodyOf(t, r)
	if r.StatusCode != 200 {
		t.Fatalf("GET /admin/notes = %d：%s", r.StatusCode, trunc(body, 300))
	}
	for _, want := range []string{"兩相消耗", "毒蝕聖果", "時光牌編制規則", "系統與直寫共用筆記"} {
		if !strings.Contains(body, want) {
			t.Fatalf("/admin/notes 缺少共用筆記內容 %q：%s", want, trunc(body, 600))
		}
	}
	if strings.Contains(body, "alice 的私人筆記不該被 admin 刪除") {
		t.Fatal("/admin/notes 不得顯示其他使用者的私人筆記")
	}

	// 不可透過 /admin/notes action=delete 誤刪私人筆記。
	r = e.postForm(t, "/admin/notes/"+strconv.Itoa(aliceNoteID), url.Values{
		"csrf": {e.csrf(t)}, "action": {"delete"},
	})
	if body := bodyOf(t, r); !strings.Contains(body, "找不到該投稿或筆記") {
		t.Fatalf("刪除私人筆記應被拒絕：%s", trunc(body, 300))
	}

	// 可刪除系統／直寫共用筆記並記錄 note:delete_shared 稽核。
	shared, err := e.db.ListSystemSharedNotes(20)
	if err != nil || len(shared) == 0 {
		t.Fatalf("ListSystemSharedNotes: %v", err)
	}
	delID := strconv.Itoa(shared[0].ID)
	r = e.postForm(t, "/admin/notes/"+delID, url.Values{
		"csrf": {e.csrf(t)}, "action": {"delete"},
	})
	if body := bodyOf(t, r); !strings.Contains(body, "已從共用知識層刪除") {
		t.Fatalf("刪除系統共用筆記後頁面：%s", trunc(body, 400))
	}
	e.srv.usage.Flush()
	logs, err := e.db.ListUserLogsFiltered(admin.ID, "admin", "note:delete_shared", "", "", time.Time{}, time.Time{}, 0, 20)
	if err != nil || len(logs) == 0 {
		t.Fatalf("缺少 note:delete_shared 稽核：err=%v logs=%+v", err, logs)
	}
}
