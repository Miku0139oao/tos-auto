package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/Miku0139oao/tos-auto/internal/db"
	"github.com/Miku0139oao/tos-auto/internal/model"
	"github.com/Miku0139oao/tos-auto/internal/parser"
)

func TestTagUIEndToEndWorkflow(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "test.db")
	manualPath := filepath.Join(t.TempDir(), "manual_tags.json")
	t.Cleanup(func() {
		_ = parser.LoadManualTagsFile(filepath.Join(t.TempDir(), "none.json"))
	})

	d, err := db.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	if err := d.UpsertTags(parser.Taxonomy); err != nil {
		t.Fatal(err)
	}
	if err := d.UpsertSkills([]model.Skill{
		{Name: "自訂測試主動", Kind: "active", Effect: "無法以正則判斷的自訂技能"},
		{Name: "每回合隨機霧化 1 個位置", Kind: "enemy", SrcID: "10007", Family: "場景技能/10007", WikiPage: "Template:特性#10007", Effect: "每回合隨機霧化 1 個位置"},
		{Name: "掉落【鏡像龍丸】", Kind: "enemy", SrcID: "3330", Effect: "鏡像龍丸"},
		{Name: "沒有技能", Kind: "enemy", Effect: "沒有技能"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := d.UpsertCards([]model.Card{
		{ID: 7777, Name: "人工標記驗收卡", Attr: "光", Race: "神族", Star: 7, ActiveSkill: "自訂測試主動"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := d.UpsertStages([]model.Stage{{
		ID:         1,
		Page:       "測試頁",
		Name:       "測試場景關",
		OpenRecord: "[]",
		Raw:        `{"scene_es_ids":["10007"]}`,
	}}); err != nil {
		t.Fatal(err)
	}

	srv, err := newTagUIServer(d, dbPath, manualPath)
	if err != nil {
		t.Fatal(err)
	}
	h := srv.routes()

	// 1) GET / 與 /api/meta
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
	if rec.Code != 200 || !bytes.Contains(rec.Body.Bytes(), []byte("神魔之塔・技能標籤手動工作台")) {
		t.Fatalf("GET / = %d", rec.Code)
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/skills?scope=scene", nil))
	if rec.Code != 200 {
		t.Fatalf("GET scene = %d", rec.Code)
	}
	var listResp struct {
		Total  int          `json:"total"`
		Counts tagUICounts  `json:"counts"`
		Items  []tagUISkill `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &listResp); err != nil || listResp.Total != 1 || listResp.Items[0].UsedCount != 1 {
		t.Fatalf("scene 異常：err=%v resp=%+v", err, listResp)
	}
	if listResp.Counts.UntaggedEnemy != 0 || listResp.Counts.UntaggedAll != 1 || listResp.Counts.SceneSkills != 1 || listResp.Counts.NonTactical != 3 {
		t.Fatalf("場景技／掉落／無技不應混入未標敵技計數：counts=%+v", listResp.Counts)
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/skills?scope=non_tactical", nil))
	if rec.Code != 200 {
		t.Fatalf("GET non_tactical = %d", rec.Code)
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &listResp); err != nil || listResp.Total != 3 {
		t.Fatalf("non_tactical 異常：err=%v resp=%+v", err, listResp)
	}

	// 2) 標記主動技並驗證卡片標籤與 manual_tags.json 同步更新
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/skills?scope=untagged_active", nil))
	if err := json.Unmarshal(rec.Body.Bytes(), &listResp); err != nil || listResp.Total != 1 {
		t.Fatalf("untagged_active 異常：err=%v resp=%+v", err, listResp)
	}
	activeID := listResp.Items[0].ID

	body, _ := json.Marshal(saveSkillReq{
		SkillIDs: []int64{activeID},
		AddTags:  []string{"cd-reduce"},
		Note:     "人工確認減 CD",
	})
	rec = httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/api/skill/save", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST save = %d (%s)", rec.Code, rec.Body.String())
	}

	c, _, err := d.GetCard("7777")
	if err != nil || len(c.Tags) != 1 || c.Tags[0] != "cd-reduce" {
		t.Fatalf("手動標記主動技後卡片應更新為 [cd-reduce]：err=%v tags=%v", err, c.Tags)
	}
	if _, ok := parser.LookupManualSkillTag("active", "", "自訂測試主動"); !ok {
		t.Fatal("應已同步寫入 manual_tags 快取與檔案")
	}

	// 3) Re-run /api/retag 仍保留
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("POST", "/api/retag", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/retag = %d (%s)", rec.Code, rec.Body.String())
	}
	c2, _, _ := d.GetCard("7777")
	if len(c2.Tags) != 1 || c2.Tags[0] != "cd-reduce" {
		t.Fatalf("Retag 後不應遺失手動標籤：%v", c2.Tags)
	}
}
