package main

import (
	"strings"
	"testing"

	"github.com/Miku0139oao/tos-auto/internal/db"
	"github.com/Miku0139oao/tos-auto/internal/model"
	"github.com/Miku0139oao/tos-auto/internal/toolapi"
)

// tos_search 只帶 kind=chronon／dragonware 不帶 query 時改為列出全部（不再報「請提供 query」）。
func TestTosSearchKindOnlyListsAll(t *testing.T) {
	api, _ := testQueryAPI(t)
	search := findTool(mcpTools(api), "tos_search")
	if search == nil {
		t.Fatal("缺少 tos_search")
	}
	out, err := search.Handler(map[string]any{"kind": "chronon", "limit": float64(5)})
	if err != nil {
		t.Fatalf("kind=chronon 無 query 應列出全部時光牌：%v", err)
	}
	hits, ok := out.([]db.Hit)
	if !ok || len(hits) == 0 {
		t.Fatalf("kind=chronon 無 query 回傳 %T %+v，期望非空 []db.Hit", out, out)
	}
	for _, h := range hits {
		if h.Kind != "chronon" {
			t.Errorf("kind=chronon 結果混入 %s：%+v", h.Kind, h)
		}
	}
	if len(hits) > 5 {
		t.Errorf("limit=5 應最多 5 筆，得到 %d", len(hits))
	}
	out, err = search.Handler(map[string]any{"kind": "dragonware", "limit": float64(5)})
	if err != nil {
		t.Fatalf("kind=dragonware 無 query 應列出全部龍刻：%v", err)
	}
	if hits, ok := out.([]db.Hit); !ok || len(hits) == 0 {
		t.Fatalf("kind=dragonware 無 query 回傳 %T %+v，期望非空", out, out)
	}
	// 其他 kind 仍要求 query（或以卡片過濾條件列出卡片）。
	if _, err := search.Handler(map[string]any{"kind": "skill"}); err == nil {
		t.Error("kind=skill 無 query 仍應回錯")
	}
	if _, err := search.Handler(map[string]any{"kind": "skill", "query": "不存在"}); err != nil {
		t.Errorf("kind=skill 有 query 不應報缺少 query：%v", err)
	}
}

// tos_get_card 接受搜尋結果的 id 欄位（{"id": 11327}）作為 card 的別名。
func TestTosGetCardAcceptsIDAlias(t *testing.T) {
	api, path := testQueryAPI(t)
	w, err := db.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.UpsertCards([]model.Card{{ID: 11327, Name: "公主 ‧ 夜刀神十香", Attr: "暗", Race: "人類", Star: 7}}); err != nil {
		t.Fatal(err)
	}
	w.Close()
	get := findTool(mcpTools(api), "tos_get_card")
	if get == nil {
		t.Fatal("缺少 tos_get_card")
	}
	out, err := get.Handler(map[string]any{"id": float64(11327)})
	if err != nil {
		t.Fatalf("tos_get_card(id=11327) 應解析為卡片：%v", err)
	}
	view, ok := out.(*toolapi.CardView)
	if !ok || view.Card.ID != 11327 {
		t.Fatalf("tos_get_card(id=11327) = %T %+v", out, out)
	}
	// 完全沒有 card／id 仍回「缺少 card 參數」。
	if _, err := get.Handler(map[string]any{}); err == nil || !strings.Contains(err.Error(), "缺少 card") {
		t.Errorf("空參數錯誤訊息 = %v", err)
	}
}

// tos_extreme_rank 找不到關卡時要提示正確用法（關卡名或 stage_id，不是活動名稱）。
func TestExtremeRankStageNotFoundHint(t *testing.T) {
	api, _ := testQueryAPI(t)
	rank := findTool(mcpTools(api), "tos_extreme_rank")
	if rank == nil {
		t.Fatal("缺少 tos_extreme_rank")
	}
	_, err := rank.Handler(map[string]any{"stage": "約會大作戰"})
	if err == nil {
		t.Fatal("不存在的關卡名稱應回錯")
	}
	if !strings.Contains(err.Error(), "tos_search kind=stage") || !strings.Contains(err.Error(), "stage_id") {
		t.Errorf("錯誤訊息應提示關卡名／stage_id 與 tos_search kind=stage：%v", err)
	}
}
