package main

// hosted 健檢工具（serve 模式）的綁定閘門、租戶隔離與 hosted 版本覆寫測試。

import (
	"fmt"
	"strings"
	"testing"

	"github.com/Miku0139oao/tos-auto/internal/db"
	"github.com/Miku0139oao/tos-auto/internal/toolapi"
)

// TestServeCheckupToolsHosted 驗證 hosted 健檢工具的可見性與綁定閘門。
// handler 以 api.UserID() 查 checkup_bindings，因此必須用 ForUser 產生的 per-request API。
func TestServeCheckupToolsHosted(t *testing.T) {
	base := testWritableAPI(t) // 暫存 SQLite；db.Open 會建滿 schema
	const userID = int64(2)
	userTools := serveToolsFor(base.ForUser(userID, toolapi.DefaultLimits), false)
	adminTools := serveToolsFor(base.ForUser(1, toolapi.DefaultLimits), true)

	// 1) 三個 checkup 工具對一般使用者與管理員都必須可見（不是 AdminOnly、也不是 V1Disabled）。
	for _, name := range []string{"tos_checkup_profile", "tos_checkup_rank", "tos_checkup_popular"} {
		if findTool(userTools, name) == nil {
			t.Fatalf("一般使用者應看得到 %s", name)
		}
		if findTool(adminTools, name) == nil {
			t.Fatalf("管理員應看得到 %s", name)
		}
	}

	// 2) 未綁定：profile 與 rank 都要回 {bound:false} 引導訊息；rank 不得先抱怨缺 stage。
	for _, name := range []string{"tos_checkup_profile", "tos_checkup_rank"} {
		out, err := findTool(userTools, name).Handler(map[string]any{})
		if err != nil {
			t.Fatalf("%s 未綁定不應回錯：%v", name, err)
		}
		m, _ := out.(map[string]any)
		if m["bound"] != false || !strings.Contains(fmt.Sprint(m["message"]), "account/checkup") {
			t.Fatalf("%s 未綁定回應 = %#v", name, m)
		}
	}

	// 3) 綁定＋背包快照：profile 應走 hostedCheckupProfile，回 card_count／level_max／cards，limit 生效。
	// cards 表需先有資料，SaveCheckupProfile 才會依 max_level 標記 LevelMax。
	if _, err := base.DB.SQL().Exec(`INSERT INTO cards(id, name, attr, race, star, max_level) VALUES
		(1001, '測試卡一', '火', '神', 6, 99),
		(1002, '測試卡二', '水', '人', 5, 10)`); err != nil {
		t.Fatalf("寫入卡片: %v", err)
	}
	if err := base.DB.SaveCheckupBinding(userID, 123456, []byte("enc"), "2026-12-11T00:00:00Z", ""); err != nil {
		t.Fatalf("SaveCheckupBinding: %v", err)
	}
	if err := base.DB.SaveCheckupProfile(
		&db.CheckupPlayer{UID: 123456, Nickname: "測試玩家"},
		[]db.CheckupCard{{CardID: 1001, Level: 99}, {CardID: 1002, Level: 1}},
		[]db.CheckupCardCopy{
			{Index: 1, CardID: 1001, Level: 99},
			{Index: 2, CardID: 1001, Level: 1},
			{Index: 3, CardID: 1002, Level: 1},
		}, "{}"); err != nil {
		t.Fatalf("SaveCheckupProfile: %v", err)
	}
	out, err := findTool(userTools, "tos_checkup_profile").Handler(map[string]any{"limit": float64(1)})
	if err != nil {
		t.Fatalf("已綁定 profile 失敗：%v", err)
	}
	m, _ := out.(map[string]any)
	shown, _ := m["cards"].([]db.CheckupCard)
	if m["card_count"] != 2 || m["copy_count"] != 3 || m["level_max"] != 1 || m["shown"] != 1 || len(shown) != 1 {
		t.Fatalf("profile 回應 = %#v", m)
	}
	if p, _ := m["player"].(db.CheckupPlayer); p.Nickname != "測試玩家" {
		t.Fatalf("profile player = %#v", m["player"])
	}

	// 4) 租戶隔離：另一個未綁定使用者即使塞 uid=123456 也必須回 bound:false（handler 忽略 args uid）。
	other := findTool(serveToolsFor(base.ForUser(3, toolapi.DefaultLimits), false), "tos_checkup_profile")
	out, err = other.Handler(map[string]any{"uid": float64(123456)})
	if err != nil {
		t.Fatalf("未綁定使用者不應回錯：%v", err)
	}
	m, _ = out.(map[string]any)
	if m["bound"] != false {
		t.Fatalf("handler 不得信任 args uid；未綁定應回 bound=false：%#v", m)
	}
	if _, ok := m["card_count"]; ok {
		t.Fatalf("未綁定不得回背包內容：%#v", m)
	}

	// 5) rank：預置極限通關資料後，以綁定 UID 的背包做個人化排行（證明接到 hostedCheckupRank）。
	if _, err := base.DB.SQL().Exec(`INSERT INTO stages(id, page, name, category, open_record) VALUES (9001, 'p', '挑戰任務 LV.10', '', '[]')`); err != nil {
		t.Fatalf("寫入關卡: %v", err)
	}
	if _, err := base.DB.SQL().Exec(`INSERT INTO extreme_teams(stage_id, leader_card_id, member_ids) VALUES (9001, 1717, '[]')`); err != nil {
		t.Fatalf("寫入隊伍: %v", err)
	}
	out, err = findTool(userTools, "tos_checkup_rank").Handler(map[string]any{"stage": "9001"})
	if err != nil {
		t.Fatalf("已綁定 rank 失敗：%v", err)
	}
	m, _ = out.(map[string]any)
	if m["uid"] != int64(123456) || m["team_count"] != 1 {
		t.Fatalf("rank 回應 = %#v", m)
	}

	// 6) 區辨 hosted 版：刪快照但保留綁定後再呼叫 profile，錯誤訊息應指引 account/checkup，
	//    而不是本機版 mcpCheckupProfile 的「tos-tool checkup import」。
	if err := base.DB.DeleteCheckupSnapshot(123456); err != nil {
		t.Fatalf("DeleteCheckupSnapshot: %v", err)
	}
	_, err = findTool(userTools, "tos_checkup_profile").Handler(map[string]any{})
	if err == nil {
		t.Fatal("快照已刪，profile 應回錯")
	}
	if msg := err.Error(); !strings.Contains(msg, "account/checkup") || strings.Contains(msg, "checkup import") {
		t.Fatalf("hosted profile 錯誤訊息不符（應指引 account/checkup）：%q", msg)
	}
}
