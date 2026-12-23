// 匯入流程：枚舉彙整串 → 解析試算表分頁 → 對位關卡 → 寫入 SQLite。
package extreme

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/Miku0139oao/tos-auto/internal/db"
)

// Importer 串接巴哈／Google 客戶端與資料庫。
type Importer struct {
	DB     *db.DB
	Client *Client
	// Now 可注入固定時間（測試用）；零值為 time.Now。
	Now func() time.Time
}

// ImportOptions 控制一次匯入的範圍。
type ImportOptions struct {
	Keyword    string
	MaxPages   int
	MaxThreads int
	MaxSheets  int
	// SheetID 只重跑指定工作表（Reimport 用）。
	SheetID string
	// Progress 若設定，會收到每一串／每一分頁的進度訊息。
	Progress func(string)
	// TrackFailures 表示這是背景快掃：討論串頁讀取失敗時，即使資料庫還沒有
	// 這串的列，也寫入一筆 status=parse_error 的失敗紀錄（含 error 與
	// fetched_at），讓下一輪依重試冷卻處理、且不重複告警；手動 ImportOne
	// 打錯編號不會留下垃圾列。
	TrackFailures bool
}

// ImportSummary 是一次匯入的統計。
type ImportSummary struct {
	Threads    int      `json:"threads"`
	Sheets     int      `json:"sheets"`
	Tabs       int      `json:"tabs"`
	Teams      int      `json:"teams"`
	Stats      int      `json:"stats"`
	Unresolved int      `json:"unresolved"`
	Errors     []string `json:"errors,omitempty"`
}

type threadCtx struct {
	Info        *ThreadInfo
	Hints       TitleHints
	StageID     int64
	HintName    string
	recordCount int
	// partial 表示這串在本輪有分頁抓取／解析失敗，隊伍數不可信、需保留舊值；
	// partialMsg 說明原因（空字串時用通用訊息）。
	partial    bool
	partialMsg string
	// resolved 表示本輪至少有一個分頁對位到關卡（stage_id>0）。跨月／整年
	// 挑戰任務彙整串的標題本身對不到單一關卡（status=no_stage），但分頁
	// 已各自對到月份關卡，不該一直當成未對位每小時重試。
	resolved bool
}

// markPartial 標記本串資料不完整；保留第一個原因。
func (tc *threadCtx) markPartial(msg string) {
	tc.partial = true
	if tc.partialMsg == "" {
		tc.partialMsg = msg
	}
}

type mainTabInfo struct {
	name     string
	stageIDs []int64
}

func (im *Importer) now() time.Time {
	if im.Now != nil {
		return im.Now()
	}
	return time.Now()
}

// Import 依關鍵字枚舉討論串並匯入其試算表。
func (im *Importer) Import(ctx context.Context, opts ImportOptions) (*ImportSummary, error) {
	refs, err := im.Client.DiscoverThreads(ctx, opts.Keyword, opts.MaxPages)
	if err != nil {
		return nil, err
	}
	return im.importRefs(ctx, refs, opts)
}

// IsSeriesTitle 回報討論串標題是否屬於「通關隊長彙整」系列。
// 極限通關資料只收錄此系列；非此系列的討論串（即使第一樓有 Google 試算表
// 連結）一律不匯入，避免任意討論串把資料寫進 extreme_* 排行。
func IsSeriesTitle(title string) bool {
	return db.IsExtremeSeriesTitle(title)
}

// ImportOne 只匯入指定討論串（除錯或單關補資料用）。
func (im *Importer) ImportOne(ctx context.Context, threadID int64) (*ImportSummary, error) {
	return im.importRefs(ctx, []ThreadRef{{ID: threadID}}, ImportOptions{})
}

// ImportThreads 只匯入指定的討論串編號（背景快掃用）；共用同一試算表的串
// 只抓取一次試算表，其餘仍各自讀取討論串頁以取得標題與連結。
func (im *Importer) ImportThreads(ctx context.Context, threadIDs []int64) (*ImportSummary, error) {
	refs := make([]ThreadRef, 0, len(threadIDs))
	for _, id := range threadIDs {
		if id > 0 {
			refs = append(refs, ThreadRef{ID: id})
		}
	}
	return im.importRefs(ctx, refs, ImportOptions{TrackFailures: true})
}

// Reimport 以資料庫既有的討論串與工作表重新解析對位，不重新抓取巴哈討論串頁；
// 供對位邏輯更新後修正既有資料。只會向 Google 試算表抓取分頁內容。
func (im *Importer) Reimport(ctx context.Context, opts ImportOptions) (*ImportSummary, error) {
	summary := &ImportSummary{}
	known, err := im.DB.ListExtremeThreads()
	if err != nil {
		return summary, err
	}
	now := im.now().UTC().Format(time.RFC3339)
	resolver := NewResolver(im.DB)
	sheets := map[string][]*threadCtx{}
	sheetOrder := []string{}
	for i := range known {
		row := &known[i]
		if strings.TrimSpace(row.Title) == "" {
			continue
		}
		hints := hintsForTitle(row.Title, row.PostedAt)
		stageID, hintName := resolver.ResolveThread(hints)
		sheetIDs := sheetIDList(row.SheetID)
		status := "ok"
		if len(sheetIDs) == 0 {
			status = "no_sheet"
		} else if stageID == 0 {
			status = "no_stage"
		}
		if stageID != row.StageID || hintName != row.StageHint || status != row.Status {
			row.StageID, row.StageHint, row.Status, row.FetchedAt = stageID, hintName, status, now
			if err := im.DB.UpsertExtremeThread(row); err != nil {
				summary.Errors = appendErr(summary.Errors, fmt.Sprintf("更新討論串 %d：%v", row.ThreadID, err))
				continue
			}
		}
		if stageID == 0 {
			summary.Unresolved++
		}
		summary.Threads++
		tc := &threadCtx{
			Info:    &ThreadInfo{ID: row.ThreadID, Title: row.Title, PostedAt: row.PostedAt},
			Hints:   hints,
			StageID: stageID, HintName: hintName,
		}
		for _, sid := range sheetIDs {
			if _, ok := sheets[sid]; !ok {
				sheetOrder = append(sheetOrder, sid)
			}
			sheets[sid] = append(sheets[sid], tc)
		}
	}
	// extreme_tabs 有、但沒有討論串引用的工作表也一併重跑。
	if ids, err := im.DB.KnownSheetIDs(); err == nil {
		seen := map[string]bool{}
		for _, sid := range sheetOrder {
			seen[sid] = true
		}
		for _, sid := range ids {
			if !seen[sid] && sid != "" {
				seen[sid] = true
				sheetOrder = append(sheetOrder, sid)
			}
		}
	}
	if opts.SheetID != "" {
		sheetOrder = []string{opts.SheetID}
	}
	if opts.MaxSheets > 0 && len(sheetOrder) > opts.MaxSheets {
		sheetOrder = sheetOrder[:opts.MaxSheets]
	}
	sheetErrors := map[string]error{}
	for _, sid := range sheetOrder {
		if err := ctx.Err(); err != nil {
			return summary, err
		}
		if err := im.importSheet(ctx, sid, sheets[sid], summary, opts); err != nil {
			sheetErrors[sid] = err
			summary.Errors = appendErr(summary.Errors, fmt.Sprintf("工作表 %s：%v", sid, err))
			continue
		}
	}
	// 回填每串的隊伍數（狀態維持重算後的判定）。只在全量重跑時回填，
	// 局部重跑（--sheet／--max-sheets）的計數不含其他工作表，會蓋掉正確值。
	// 與 importRefs 相同：只有該串所有工作表都完整處理、沒有工作表錯誤或
	// partial 分頁時才更新（包含更新為 0 與清除殘留錯誤）；資料不完整時
	// 保留舊 record_count 並記錄錯誤原因，避免把偏小的部分計數寫回去。
	if opts.SheetID == "" && opts.MaxSheets == 0 {
		tcByID := threadsWithCount(sheets)
		for i := range known {
			row := &known[i]
			tc, ok := tcByID[row.ThreadID]
			if !ok {
				continue
			}
			sids := sheetIDList(row.SheetID)
			if len(sids) == 0 {
				continue
			}
			var msgs []string
			complete := true
			for _, sid := range sids {
				if serr, has := sheetErrors[sid]; has {
					complete = false
					msgs = append(msgs, fmt.Sprintf("試算表 %s：%v", sid, serr))
				}
			}
			if tc.partial {
				complete = false
				msg := tc.partialMsg
				if msg == "" {
					msg = "部分分頁抓取或解析失敗"
				}
				msgs = append(msgs, msg)
			}
			if !complete {
				if errMsg := strings.Join(msgs, "；"); errMsg != "" && row.Error != errMsg {
					row.Error = errMsg
					_ = im.DB.UpsertExtremeThread(row)
				}
				continue
			}
			changed := false
			if row.RecordCount != tc.recordCount {
				row.RecordCount = tc.recordCount
				changed = true
			}
			if row.Error != "" {
				row.Error = ""
				changed = true
			}
			if changed {
				_ = im.DB.UpsertExtremeThread(row)
			}
		}
	}
	return summary, nil
}

// sheetIDList 切開極限通關彙整串儲存的逗號分隔工作表編號。
func sheetIDList(s string) []string {
	var out []string
	for _, sid := range strings.Split(s, ",") {
		if sid = strings.TrimSpace(sid); sid != "" {
			out = append(out, sid)
		}
	}
	return out
}

func (im *Importer) importRefs(ctx context.Context, refs []ThreadRef, opts ImportOptions) (*ImportSummary, error) {
	summary := &ImportSummary{}
	if opts.MaxThreads > 0 && len(refs) > opts.MaxThreads {
		refs = refs[:opts.MaxThreads]
	}
	resolver := NewResolver(im.DB)
	now := im.now().UTC().Format(time.RFC3339)
	// 既有彙整串先載入：刷新時保留 record_count，試算表暫時抓不到時
	// 不會把隊伍數洗成 0（舊隊伍仍在 extreme_teams）。
	known, _ := im.DB.ListExtremeThreads()
	existing := map[int64]db.ExtremeThread{}
	for _, row := range known {
		existing[row.ThreadID] = row
	}

	sheetOrder := []string{}
	sheets := map[string][]*threadCtx{}
	rows := map[int64]*db.ExtremeThread{}
	// failedRefs 記錄本輪明確指定、但討論串頁沒有成功匯入的串（抓取失敗、
	// 標題不屬於系列、寫入失敗）。稍後對齊共用試算表的既有串時要跳過它們，
	// 不能把它們當成「已隨本輪刷新」而清掉錯並蓋掉 fetched_at。
	failedRefs := map[int64]bool{}
	for _, ref := range refs {
		if err := ctx.Err(); err != nil {
			return summary, err
		}
		info, err := im.Client.Thread(ctx, ref.ID)
		if err != nil {
			failedRefs[ref.ID] = true
			msg := fmt.Sprintf("讀取討論串 %d：%v", ref.ID, err)
			summary.Errors = appendErr(summary.Errors, msg)
			// 記錄失敗嘗試，讓背景快掃依冷卻重試而非每輪當成新候選重複告警。
			if prev, ok := existing[ref.ID]; ok {
				prev.Error = msg
				prev.FetchedAt = now
				_ = im.DB.UpsertExtremeThread(&prev)
			} else if opts.TrackFailures {
				_ = im.DB.UpsertExtremeThread(&db.ExtremeThread{
					ThreadID: ref.ID, Status: "parse_error", Error: msg, FetchedAt: now,
				})
			}
			continue
		}
		if !IsSeriesTitle(info.Title) {
			failedRefs[ref.ID] = true
			summary.Errors = appendErr(summary.Errors, fmt.Sprintf(
				"討論串 %d 標題不屬於「%s」系列，略過（%s）", ref.ID, db.ExtremeSeriesMarker, condense(info.Title, 40)))
			continue
		}
		hints := hintsForTitle(info.Title, info.PostedAt)
		stageID, hintName := resolver.ResolveThread(hints)
		status := "ok"
		if len(info.SheetIDs) == 0 {
			status = "no_sheet"
		} else if stageID == 0 {
			status = "no_stage"
		}
		if stageID == 0 {
			summary.Unresolved++
		}
		row := &db.ExtremeThread{
			ThreadID: info.ID, Title: info.Title, Author: info.Author, PostedAt: info.PostedAt,
			SheetID: strings.Join(info.SheetIDs, ","), StageHint: hintName, StageID: stageID,
			Status: status, FetchedAt: now, RecordCount: existing[info.ID].RecordCount,
		}
		if err := im.DB.UpsertExtremeThread(row); err != nil {
			failedRefs[ref.ID] = true
			summary.Errors = appendErr(summary.Errors, fmt.Sprintf("寫入討論串 %d：%v", info.ID, err))
			continue
		}
		tc := &threadCtx{Info: info, Hints: hints, StageID: stageID, HintName: hintName}
		rows[info.ID] = row
		summary.Threads++
		for _, sid := range info.SheetIDs {
			if _, ok := sheets[sid]; !ok {
				sheetOrder = append(sheetOrder, sid)
			}
			sheets[sid] = append(sheets[sid], tc)
		}
		progressf(opts, "#%d %s → %s（%d 張表）", info.ID, condense(info.Title, 40), statusText(stageID, hintName), len(info.SheetIDs))
	}

	if opts.MaxSheets > 0 && len(sheetOrder) > opts.MaxSheets {
		sheetOrder = sheetOrder[:opts.MaxSheets]
	}
	// 以資料庫中既有的彙整串補齊共用工作表的對位：只補匯入單一串時，
	// 同一本表的其他關卡分頁仍能維持原本的 stage 對位，不會被洗成 0。
	for _, row := range known {
		if _, ok := rows[row.ThreadID]; ok || strings.TrimSpace(row.Title) == "" {
			continue
		}
		tc := &threadCtx{
			Info:     &ThreadInfo{ID: row.ThreadID, Title: row.Title, PostedAt: row.PostedAt},
			Hints:    hintsForTitle(row.Title, row.PostedAt),
			StageID:  row.StageID,
			HintName: row.StageHint,
		}
		for _, sid := range strings.Split(row.SheetID, ",") {
			sid = strings.TrimSpace(sid)
			list, ok := sheets[sid]
			if !ok {
				continue // 只補進這次要處理的工作表
			}
			dup := false
			for _, x := range list {
				if x.Info.ID == row.ThreadID {
					dup = true
					break
				}
			}
			if !dup {
				sheets[sid] = append(list, tc)
			}
		}
	}
	sheetErrors := map[string]error{}
	for _, sid := range sheetOrder {
		if err := ctx.Err(); err != nil {
			return summary, err
		}
		if err := im.importSheet(ctx, sid, sheets[sid], summary, opts); err != nil {
			sheetErrors[sid] = err
			summary.Errors = appendErr(summary.Errors, fmt.Sprintf("工作表 %s：%v", sid, err))
		}
	}
	// 工作表整批抓取失敗時，討論串頁本身是抓成功的（fetched_at 仍誠實），
	// 但資料不完整：在討論串列標記 error，讓呼叫端知道 record_count 不是這次的結果。
	tcByID := threadsWithCount(sheets)
	for _, row := range rows {
		var msgs []string
		for _, sid := range sheetIDList(row.SheetID) {
			if serr, ok := sheetErrors[sid]; ok {
				msgs = append(msgs, fmt.Sprintf("試算表 %s：%v", sid, serr))
			}
		}
		if tc, ok := tcByID[row.ThreadID]; ok && tc.partial {
			msg := tc.partialMsg
			if msg == "" {
				msg = "部分分頁抓取或解析失敗"
			}
			msgs = append(msgs, msg)
		}
		if len(msgs) > 0 {
			row.Error = strings.Join(msgs, "；")
			_ = im.DB.UpsertExtremeThread(row)
		}
	}

	// 回填每串的隊伍數（狀態維持原判定）。只有「這輪完整處理了該串的所有
	// 工作表、且沒有任何錯誤」才更新——包含更新為 0：上游清空分頁時隊伍數
	// 必須真的下降；局部抓取或失敗的串保留舊值，免得把部分數量當成完整值。
	processed := map[string]bool{}
	for _, sid := range sheetOrder {
		processed[sid] = true
	}
	completeSheets := func(row *db.ExtremeThread) bool {
		sids := sheetIDList(row.SheetID)
		if len(sids) == 0 {
			return false
		}
		for _, sid := range sids {
			if _, serr := sheetErrors[sid]; serr || !processed[sid] {
				return false
			}
		}
		return true
	}
	for id, tc := range tcByID {
		row, ok := rows[id]
		if !ok || tc.partial || row.Error != "" {
			continue
		}
		if !completeSheets(row) {
			continue
		}
		changed := false
		// 標題只對到「整年／跨月」而無單一關卡的串（status=no_stage），
		// 若分頁已對位到月份關卡就算已處理，改記 ok，不必每小時重試。
		if row.Status == "no_stage" && tc.resolved {
			row.Status = "ok"
			changed = true
		}
		if tc.recordCount != row.RecordCount {
			row.RecordCount = tc.recordCount
			changed = true
		}
		if changed {
			_ = im.DB.UpsertExtremeThread(row)
		}
	}
	// 共用同一試算表的其他討論串（不在本輪 refs 內，但對位時已補進 threads）：
	// 隊伍與統計已隨本輪重建，若它引用的工作表全都在本輪完整處理且無錯誤，
	// 一併對齊 fetched_at／record_count，避免背景快掃下一趟把同一張表當成
	// 「尚未跟上新回文」而重複匯入。
	for i := range known {
		row := &known[i]
		if _, ok := rows[row.ThreadID]; ok || failedRefs[row.ThreadID] {
			continue
		}
		tc, ok := tcByID[row.ThreadID]
		if !ok || tc.partial || !completeSheets(row) {
			continue
		}
		row.RecordCount = tc.recordCount
		row.Error = ""
		row.FetchedAt = now
		_ = im.DB.UpsertExtremeThread(row)
	}
	return summary, nil
}

func (im *Importer) importSheet(ctx context.Context, sheetID string, threads []*threadCtx, summary *ImportSummary, opts ImportOptions) error {
	tabs, err := im.Client.SheetTabs(ctx, sheetID)
	if err != nil {
		return err
	}
	// 公開試算表的 htmlview 一定列得出分頁；0 個分頁代表拿到的是登入或
	// 錯誤頁（HTTP 200 但沒有內容），不能當成「已成功刷新」。
	if len(tabs) == 0 {
		return fmt.Errorf("分頁清單為空（可能是登入或錯誤頁）")
	}
	summary.Sheets++
	now := im.now().UTC().Format(time.RFC3339)
	type statsPending struct {
		tab    Tab
		counts map[int64]int
	}
	var pending []statsPending
	var mainTabs []mainTabInfo
	var emptyTabs []Tab // 解析到 0 隊的主表分頁；稍後判斷是上游清空或錯誤頁
	mainTeams := 0
	threadStages := map[int64]map[int64]bool{}

	for _, tab := range tabs {
		if err := ctx.Err(); err != nil {
			return err
		}
		kind := TabKindByName(tab.Name)
		if kind == "other" {
			continue
		}
		trows, err := im.Client.TabCSV(ctx, sheetID, tab.GID)
		if err != nil {
			summary.Errors = appendErr(summary.Errors, fmt.Sprintf("分頁 %s／%s：%v", sheetID, tab.Name, err))
			for _, t := range threads {
				t.markPartial(fmt.Sprintf("分頁 %s 抓取失敗", tab.Name))
			}
			continue
		}
		if kind == "stats" {
			if counts := ParseStatsTab(trows); len(counts) > 0 {
				pending = append(pending, statsPending{tab: tab, counts: counts})
			}
			continue
		}
		teams := ParseMainTab(trows)
		if len(teams) == 0 {
			emptyTabs = append(emptyTabs, tab)
			continue
		}
		mainTeams += len(teams)
		tc := matchTabThread(tab.Name, threads)
		stageSet := map[int64]bool{}
		resolver := NewResolver(im.DB)
		// 合作活動總表常用「日期＋頭目」分頁；沒有串可對時，用頭目反查關卡。
		tabBossStage := resolver.ResolveTabBoss(tab.Name)
		tabYear, _, _ := ParseTabLabel(tab.Name)
		for i := range teams {
			teams[i].SheetID = sheetID
			teams[i].GID = tab.GID
			teams[i].TabName = tab.Name
			stageID := int64(0)
			if tc != nil {
				teams[i].ThreadID = tc.Info.ID
				if tc.Hints.IsChallenge {
					section := teams[i].Section
					// 區段常只有月份（如「12月-LV10」），用分頁名的年份補足。
					stageID = resolver.ResolveSectionYear(tc.Hints, section, tabYear)
					// 區段沒有自己的年份時，才改用分頁名（單一關卡分頁常無區段欄）。
					if stageID == 0 && section != tab.Name && !labelHasYear(section) {
						stageID = resolver.ResolveSectionYear(tc.Hints, tab.Name, tabYear)
					}
				}
				// 標籤自帶年月卻對不上時，不要退回彙整串的預設關卡（避免把
				// 2023 年彙總或他月資料記成本月）；只有完全沒有時間線索才後援。
				if stageID == 0 && !labelSpecifiesTime(teams[i].Section) && !labelSpecifiesTime(tab.Name) {
					stageID = tc.StageID
				}
			}
			if stageID == 0 {
				stageID = tabBossStage
			}
			teams[i].StageID = stageID
			if stageID > 0 {
				stageSet[stageID] = true
				if tc != nil {
					tc.resolved = true
					if threadStages[tc.Info.ID] == nil {
						threadStages[tc.Info.ID] = map[int64]bool{}
					}
					threadStages[tc.Info.ID][stageID] = true
				}
			}
		}
		tabRec := &db.ExtremeTab{
			SheetID: sheetID, GID: tab.GID, Name: tab.Name, Kind: "main",
			StageID: firstID(stageSet), RecordCount: len(teams), FetchedAt: now,
		}
		if tc != nil {
			tabRec.ThreadID = tc.Info.ID
		}
		if err := im.DB.ReplaceExtremeTab(tabRec, teams, nil); err != nil {
			summary.Errors = appendErr(summary.Errors, fmt.Sprintf("寫入分頁 %s／%s：%v", sheetID, tab.Name, err))
			continue
		}
		summary.Tabs++
		summary.Teams += len(teams)
		if tc != nil {
			tc.recordCount += len(teams)
		}
		mainTabs = append(mainTabs, mainTabInfo{name: tab.Name, stageIDs: sortedIDs(stageSet)})
		progressf(opts, "  %s：%d 隊（%s）", tab.Name, len(teams), stageText(stageSet))
	}

	// 主表分頁解析到 0 隊：上游把分頁清空時，舊隊伍必須真的消失；但整份
	// 匯出都解析不到隊伍，更可能是 Google 回 200 的錯誤頁——只有同一本表
	// 還有其他分頁正常解析時，才把 0 隊分頁視為已清空並刪除舊隊伍。
	if len(emptyTabs) > 0 {
		if mainTeams == 0 {
			hadData := false
			for _, tab := range emptyTabs {
				if has, _ := im.DB.ExtremeTabHasTeams(sheetID, tab.GID); has {
					hadData = true
					break
				}
			}
			if hadData {
				summary.Errors = appendErr(summary.Errors, fmt.Sprintf(
					"分頁 %s：所有主表分頁都解析不到隊伍（可能是匯出錯誤頁），保留舊資料", sheetID))
				for _, t := range threads {
					t.markPartial("所有主表分頁都解析不到隊伍（可能是匯出錯誤頁），保留舊資料")
				}
			}
			// 沒有舊資料：新表尚無投稿，安靜略過。
		} else {
			for _, tab := range emptyTabs {
				has, _ := im.DB.ExtremeTabHasTeams(sheetID, tab.GID)
				if !has {
					continue // 原本就沒有隊伍，無需改寫
				}
				tabRec := &db.ExtremeTab{
					SheetID: sheetID, GID: tab.GID, Name: tab.Name, Kind: "main",
					RecordCount: 0, FetchedAt: now,
				}
				if tc := matchTabThread(tab.Name, threads); tc != nil {
					tabRec.ThreadID = tc.Info.ID
				}
				if err := im.DB.ReplaceExtremeTab(tabRec, nil, nil); err != nil {
					summary.Errors = appendErr(summary.Errors, fmt.Sprintf("清空分頁 %s／%s：%v", sheetID, tab.Name, err))
					for _, t := range threads {
						t.markPartial(fmt.Sprintf("清空分頁 %s 失敗", tab.Name))
					}
					continue
				}
				summary.Tabs++
				progressf(opts, "  %s：已清空（0 隊）", tab.Name)
			}
		}
	}

	for _, p := range pending {
		statsYear, statsMonth, _ := ParseTabLabel(p.tab.Name)
		tc := matchTabThread(p.tab.Name, threads)
		// 統計分頁自帶年份而彙整串屬不同年份時（跨年度總表），不繼承該串。
		if tc != nil && statsYear > 0 && tc.Hints.Year > 0 && tc.Hints.Year != statsYear {
			tc = nil
		}
		stageIDs := map[int64]bool{}
		// 有月份線索時先對到同月主表分頁：同一分頁的統計只屬於該月，
		// 不該繼承整串（例如整年彙總串）的所有關卡。標籤沒年份時
		// 以彙整串的年為準，避免跨年度總表同月多筆全被套用。
		refYear := statsYear
		if refYear == 0 && tc != nil {
			refYear = tc.Hints.Year
		}
		if statsMonth > 0 {
			for _, mt := range mainTabs {
				mtYear, m, _ := ParseTabLabel(mt.name)
				if m != statsMonth {
					continue
				}
				if refYear > 0 && mtYear > 0 && mtYear != refYear {
					continue
				}
				for _, id := range mt.stageIDs {
					stageIDs[id] = true
				}
			}
		}
		// 只有年份、沒有月份（「2023年出場統計」）是整年彙總，
		// 不對應任何單一月份關卡，也不繼承彙整串的關卡。
		annual := statsYear > 0 && statsMonth == 0
		if len(stageIDs) == 0 && tc != nil && !annual {
			for id := range threadStages[tc.Info.ID] {
				stageIDs[id] = true
			}
			// 標籤自帶時間（尤其「2023年統計」整年彙總）時，不把統計
			// 塞進彙整串的預設單一關卡。
			if len(stageIDs) == 0 && tc.StageID > 0 && !labelSpecifiesTime(p.tab.Name) {
				stageIDs[tc.StageID] = true
			}
		}
		if len(stageIDs) == 0 {
			if id := NewResolver(im.DB).ResolveTabBoss(p.tab.Name); id > 0 {
				stageIDs[id] = true
			}
		}
		var stats []db.ExtremeCardStat
		for id := range stageIDs {
			for card, n := range p.counts {
				stats = append(stats, db.ExtremeCardStat{
					SheetID: sheetID, GID: p.tab.GID, StageID: id, CardID: card, Appearances: n,
				})
			}
		}
		if len(stats) == 0 {
			// 對不上關卡時仍保存（stage_id=0），之後可重跑對位。
			for card, n := range p.counts {
				stats = append(stats, db.ExtremeCardStat{
					SheetID: sheetID, GID: p.tab.GID, StageID: 0, CardID: card, Appearances: n,
				})
			}
		}
		tabRec := &db.ExtremeTab{
			SheetID: sheetID, GID: p.tab.GID, Name: p.tab.Name, Kind: "stats",
			StageID: firstID(stageIDs), RecordCount: len(stats), FetchedAt: now,
		}
		if tc != nil {
			tabRec.ThreadID = tc.Info.ID
		}
		if err := im.DB.ReplaceExtremeTab(tabRec, nil, stats); err != nil {
			summary.Errors = appendErr(summary.Errors, fmt.Sprintf("寫入統計 %s／%s：%v", sheetID, p.tab.Name, err))
			continue
		}
		summary.Tabs++
		summary.Stats += len(stats)
		progressf(opts, "  %s：%d 筆出場統計", p.tab.Name, len(p.counts))
	}
	return nil
}

// hintsForTitle 解析彙整串標題；標題只有月份、沒有年份時用發文時間
// 補年份（見 PostedYearForMonth）。沒有可靠推論就不補，由上層回 0 而非猜。
func hintsForTitle(title, postedAt string) TitleHints {
	hints := ParseTitleHints(title)
	if hints.Year == 0 && hints.Month > 0 {
		if posted, ok := ParsePostedAt(postedAt); ok {
			hints.Year = PostedYearForMonth(hints.Month, posted)
		}
	}
	return hints
}

// matchTabThread 依頭目名、關卡名與年月／難度挑出最可能的分頁所屬彙整串。
// 分頁名有年份時（跨年度歷史總表），年份不同就不以月份／難度加分。
// 同分時固定取編號較新的彙整串，避免完整匯入與 --thread 重匯因順序不同而改變對位。
func matchTabThread(name string, threads []*threadCtx) *threadCtx {
	tabYear, tabMonth, tabLevel := ParseTabLabel(name)
	var best *threadCtx
	bestScore := 0
	for _, t := range threads {
		score := 0
		for _, tok := range t.Hints.MatchTokens() {
			if tok != "" && strings.Contains(name, tok) {
				score += 3
			}
		}
		yearOK := tabYear == 0 || t.Hints.Year == 0 || t.Hints.Year == tabYear
		if yearOK {
			if tabYear > 0 && t.Hints.Year == tabYear {
				score += 2
			}
			if tabMonth > 0 && t.Hints.Month == tabMonth {
				score += 2
				if tabLevel != "" && t.Hints.HasLevel(tabLevel) {
					score += 3
				}
			}
		}
		if score > bestScore || (score == bestScore && score > 0 && best != nil && t.Info.ID > best.Info.ID) {
			best, bestScore = t, score
		}
	}
	return best
}

// labelHasYear 回報標籤是否自帶年份。
func labelHasYear(label string) bool {
	year, _, _ := ParseTabLabel(label)
	return year > 0
}

// labelSpecifiesTime 回報標籤是否自帶年份或月份（含整年彙總）。
func labelSpecifiesTime(label string) bool {
	year, month, _ := ParseTabLabel(label)
	return year > 0 || month > 0
}

// threadsWithCount 收集所有出現在各工作表串接中的 threadCtx。
func threadsWithCount(sheets map[string][]*threadCtx) map[int64]*threadCtx {
	out := map[int64]*threadCtx{}
	for _, list := range sheets {
		for _, tc := range list {
			out[tc.Info.ID] = tc
		}
	}
	return out
}

func appendErr(list []string, msg string) []string {
	if len(list) >= 20 {
		return list
	}
	return append(list, msg)
}

func progressf(opts ImportOptions, format string, args ...any) {
	if opts.Progress != nil {
		opts.Progress(fmt.Sprintf(format, args...))
	}
}

func condense(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

func statusText(stageID int64, hint string) string {
	if stageID > 0 {
		return fmt.Sprintf("stage %d（%s）", stageID, hint)
	}
	if hint != "" {
		return "未對位（" + hint + "）"
	}
	return "未對位"
}

func firstID(set map[int64]bool) int64 {
	ids := sortedIDs(set)
	if len(ids) == 0 {
		return 0
	}
	return ids[0]
}

func sortedIDs(set map[int64]bool) []int64 {
	ids := make([]int64, 0, len(set))
	for id := range set {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids
}

func stageText(set map[int64]bool) string {
	if len(set) == 0 {
		return "未對位"
	}
	ids := sortedIDs(set)
	parts := make([]string, len(ids))
	for i, id := range ids {
		parts[i] = fmt.Sprint(id)
	}
	return "stage " + strings.Join(parts, ",")
}
