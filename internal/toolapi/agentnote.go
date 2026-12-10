// Agent 筆記 API：MCP 自學習（remember／recall）與卡片回覆附掛。
package toolapi

import "github.com/Miku0139oao/tos-auto/internal/db"

// RememberNote 寫入或更新一則 Agent 筆記，回傳筆記編號。
// ID > 0 時更新該則；否則以 (kind, key, text) 去重。
func (a *API) RememberNote(n db.AgentNote) (int, error) {
	return a.DB.SaveAgentNote(n)
}

// RecallNotes 檢索 Agent 筆記（confirmed 優先），並累計被召回次數。
func (a *API) RecallNotes(query, kind string, limit int) ([]db.AgentNote, error) {
	notes, err := a.DB.SearchAgentNotes(query, kind, limit)
	if err != nil {
		return nil, err
	}
	ids := make([]int, len(notes))
	for i, n := range notes {
		ids[i] = n.ID
	}
	if err := a.DB.IncrementAgentNoteHits(ids); err != nil {
		return nil, err
	}
	return notes, nil
}

// NotesForCard 取與卡片相關的筆記（best-effort；失敗時回 nil，不影響卡片查詢）。
func (a *API) NotesForCard(cardID int, name string) []db.AgentNote {
	notes, err := a.DB.AgentNotesForCard(cardID, name, 5)
	if err != nil {
		return nil
	}
	return notes
}
