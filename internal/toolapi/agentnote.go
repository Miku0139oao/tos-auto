// Agent 筆記 API：MCP 自學習（remember／recall）與卡片回覆附掛。
// 所有方法都以 API 目前的身分（ForUser 設定的 userID）操作：
// 私人筆記與共享層（user_id=0）隔離，recall 只可見共享層＋自己。
package toolapi

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/Miku0139oao/tos-auto/internal/db"
)

// RememberNote 寫入或更新一則 Agent 筆記，回傳筆記編號。
// ID > 0 時更新該則（僅限自己的私人筆記）；否則在同一身分內以 (kind, key, text) 去重。
// serve 模式會檢查配額：單則字元上限、私人筆記則數上限（僅新增時）與
// 總位元組上限（新增與更新皆檢查，更新以「目前總量 − 舊內容 + 新內容」計）。
func (a *API) RememberNote(n db.AgentNote) (int, error) {
	if lim := a.limits; lim != nil {
		if lim.MaxNoteChars > 0 && utf8.RuneCountInString(strings.TrimSpace(n.Text)) > lim.MaxNoteChars {
			return 0, fmt.Errorf("筆記過長（上限 %d 字元）", lim.MaxNoteChars)
		}
		if a.userID > 0 && ((n.ID == 0 && lim.MaxNotes > 0) || lim.MaxNoteBytes > 0) {
			// 總量一律以 UTF-8 位元組計，與下列 len(n.Text) 的語義一致：
			// db.NoteUsageFor 的 SQLite LENGTH(text) 對 TEXT 回傳字元數，中文會被少算
			// 成實際位元組的約 1/3，讓總量上限可被放大約 3 倍。私人筆記則數有上限
			// （MaxNotes），在此加總實際內容位元組的成本有界。
			notes, err := a.DB.NotesForExport(a.userID)
			if err != nil {
				return 0, err
			}
			if n.ID == 0 && lim.MaxNotes > 0 && int64(len(notes)) >= lim.MaxNotes {
				return 0, fmt.Errorf("私人筆記已達上限（%d 則），請先更新或刪除舊筆記", lim.MaxNotes)
			}
			var total int64
			oldBytes := int64(-1)
			for i := range notes {
				b := int64(len(notes[i].Text))
				total += b
				if n.ID > 0 && notes[i].ID == n.ID {
					oldBytes = b
				}
			}
			// 更新既有筆記時不可跳過總量檢查；找不到目標（不存在或非自己的筆記）
			// 時不在此報錯，交由 SaveAgentNoteFor 回傳「找不到筆記」。
			if lim.MaxNoteBytes > 0 && (n.ID == 0 || oldBytes >= 0) {
				newTotal := total + int64(len(strings.TrimSpace(n.Text)))
				if oldBytes >= 0 {
					newTotal -= oldBytes
				}
				if newTotal > lim.MaxNoteBytes {
					return 0, fmt.Errorf("私人筆記總量已達上限（%d MiB），請先更新或刪除舊筆記", lim.MaxNoteBytes>>20)
				}
			}
		}
	}
	return a.DB.SaveAgentNoteFor(a.userID, n)
}

// RememberSharedNote 直接寫入或更新共享知識層（user_id=0、origin_user_id=NULL）。
// 權限控管由呼叫端（僅管理員或本機模式）把關；不計入個人私人筆記數量上限。
func (a *API) RememberSharedNote(n db.AgentNote) (int, error) {
	if lim := a.limits; lim != nil && lim.MaxNoteChars > 0 {
		if utf8.RuneCountInString(strings.TrimSpace(n.Text)) > lim.MaxNoteChars {
			return 0, fmt.Errorf("筆記過長（上限 %d 字元）", lim.MaxNoteChars)
		}
	}
	return a.DB.SaveAgentNoteFor(0, n)
}

// RecallNotes 檢索筆記（共享層＋自己，confirmed 優先），並盡力累計被召回次數（唯讀連線時略過遞增）。
func (a *API) RecallNotes(query, kind string, limit int) ([]db.AgentNote, error) {
	notes, err := a.DB.SearchAgentNotesFor(a.userID, query, kind, limit)
	if err != nil {
		return nil, err
	}
	ids := make([]int, len(notes))
	for i, n := range notes {
		ids[i] = n.ID
	}
	if err := a.DB.IncrementAgentNoteHits(ids); err != nil && !strings.Contains(strings.ToLower(err.Error()), "readonly") {
		return nil, err
	}
	return notes, nil
}

// NotesForCard 取與卡片相關的筆記（共享層＋自己；best-effort，失敗時回 nil）。
func (a *API) NotesForCard(cardID int, name string) []db.AgentNote {
	notes, err := a.DB.AgentNotesForCardFor(a.userID, cardID, name, 5)
	if err != nil {
		return nil
	}
	return notes
}

// PromoteNote 將自己的一則私人筆記發布到共享層（僅管理員；權限由工具層控管）。
func (a *API) PromoteNote(noteID int) error {
	return a.DB.PromoteNote(a.userID, noteID)
}

// DemoteNote 將共享層一則曾 promote 的筆記還原給原擁有者（僅管理員；權限由工具層控管）。
func (a *API) DemoteNote(noteID int) error {
	return a.DB.DemoteNote(noteID)
}

// ProposeNote 將自己在遠端（具使用者身分）的私人筆記投稿到共用層審核佇列。
// 本機 stdio 模式（userID=0）寫入的本來就是共用層，不需要投稿。
func (a *API) ProposeNote(noteID int) error {
	if a.userID <= 0 {
		return fmt.Errorf("本機模式沒有使用者身分（筆記本來就寫入共用層），不需要投稿；遠端 tos-ai.app 模式才能投稿審核")
	}
	if noteID <= 0 {
		return fmt.Errorf("請提供有效的筆記編號（id）")
	}
	return a.DB.ProposeNote(a.userID, noteID)
}

// WithdrawProposal 撤回自己尚未被審核的共用層投稿。
func (a *API) WithdrawProposal(noteID int) error {
	if a.userID <= 0 {
		return fmt.Errorf("本機模式沒有使用者身分，無法撤回投稿")
	}
	if noteID <= 0 {
		return fmt.Errorf("請提供有效的筆記編號（id）")
	}
	return a.DB.WithdrawProposal(a.userID, noteID)
}
