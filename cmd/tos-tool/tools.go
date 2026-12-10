package main

import (
	"context"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Miku0139oao/tos-auto/internal/checkup"
	"github.com/Miku0139oao/tos-auto/internal/db"
	"github.com/Miku0139oao/tos-auto/internal/mcp"
	"github.com/Miku0139oao/tos-auto/internal/toolapi"
)

// mcpInstructions 會隨 initialize 回應送給 client（LLM 的系統提示補充）。
const mcpInstructions = `神魔之塔攻略資料庫（資料來自繁體中文維基，每週增量更新）。
使用建議：
1. 先 tos_get_stage / tos_search 確認關卡與敵人技能的正確名稱。
2. 以 tos_counters 查詢敵技家族的破解手段（硬解卡片標籤＋軟解策略）。
3. 以 tos_find_cards_by_tag / tos_search 找出實際可用的卡片，注意屬性、種族、空間限制。
4. 組隊建議務必核對：卡片是否存在於資料庫、技能是否對應敵技、隊伍限制是否滿足。
5. 需要圖卡時呼叫 tos_render_image（kind=card|enemy|stage），回傳 SVG 路徑、資料版本與內容雜湊；卡片會嵌入維基角色圖。需要可直接分享的點陣圖時帶 png:true（結果含 png_file；轉檔失敗時 png_error 說明原因，SVG 仍有效）。
6. 需要「實際通關隊伍」時用 tos_extreme_rank（巴哈彙整串＋Google 試算表的極限通關投稿）；同名挑戰任務要指定月份或難度（如「2025/12月EX.1」）以免混到其他月份。
7. 使用者已在本機登入健檢中心（checkup login／import）時，用 tos_checkup_profile 看背包、tos_checkup_rank 看「我的背包能組出哪些極限通關隊伍」；tos_checkup_popular 查常用隊長與建議組合（免登入；回傳的 count 是名次，不是次數）。驗證碼只在使用者手上，勿代為登入。`

// ───────────────────────── 工具結構定義 ─────────────────────────

func obj(properties map[string]any, required ...string) map[string]any {
	s := map[string]any{"type": "object", "properties": properties}
	if len(required) > 0 {
		s["required"] = required
	}
	return s
}

func strProp(desc string) map[string]any {
	return map[string]any{"type": "string", "description": desc}
}

func intProp(desc string) map[string]any {
	return map[string]any{"type": "integer", "description": desc}
}

func boolProp(desc string) map[string]any {
	return map[string]any{"type": "boolean", "description": desc}
}

func argStr(args map[string]any, key string) string {
	if v, ok := args[key].(string); ok {
		return v
	}
	return ""
}

func argInt(args map[string]any, key string, def int) int {
	switch v := args[key].(type) {
	case float64:
		return int(v)
	case int:
		return v
	case string:
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return def
}

// mcpTools 回傳所有暴露給 MCP client 的工具。
func mcpTools(api *toolapi.API) []mcp.Tool {
	return []mcp.Tool{
		{
			Name: "tos_search",
			Description: "全文檢索神魔之塔資料庫的卡片、技能與關卡。支援中文關鍵字（卡片名、技能名、關卡名、效果內文）" +
				"以及屬性/種族/星數/空間過濾。用於：確認名稱、找符合條件的卡片、找含特定效果的技能。",
			InputSchema: obj(map[string]any{
				"query":    strProp("搜尋關鍵字（中文），可與過濾條件併用"),
				"kind":     strProp("限制類型：card | skill | stage（預設全部）"),
				"attr":     strProp("屬性：水/火/木/光/暗/無（僅作用於卡片）"),
				"race":     strProp("種族：人類/獸類/妖精類/龍類/神族/魔族/機械族"),
				"min_star": intProp("最低星數（僅卡片）"),
				"max_cost": intProp("最大隊伍空間（僅卡片）"),
				"limit":    intProp("結果上限（預設 15，最大 100）"),
			}),
			Handler: func(args map[string]any) (any, error) {
				query := argStr(args, "query")
				kind := argStr(args, "kind")
				if kind != "" && kind != "card" && kind != "skill" && kind != "stage" {
					return nil, fmt.Errorf("kind 只能是 card、skill 或 stage")
				}
				if strings.TrimSpace(query) == "" &&
					argStr(args, "attr") == "" && argStr(args, "race") == "" &&
					argInt(args, "min_star", 0) == 0 && argInt(args, "max_cost", 0) == 0 {
					return nil, fmt.Errorf("請提供 query（或卡片過濾條件 attr / race / min_star / max_cost）")
				}
				return api.Search(db.SearchOptions{
					Query:   query,
					Kind:    kind,
					Attr:    argStr(args, "attr"),
					Race:    argStr(args, "race"),
					MinStar: argInt(args, "min_star", 0),
					MaxCost: argInt(args, "max_cost", 0),
					Limit:   argInt(args, "limit", 15),
				})
			},
		},
		{
			Name: "tos_get_card",
			Description: "取得單一卡片完整資料：編號、屬性、種族、星數、空間、滿等三圍、主動技、隊長技、功能標籤、取得方式。" +
				"輸入可為卡片編號（如 1234）、正式名稱或維基別名。",
			InputSchema: obj(map[string]any{
				"card": strProp("卡片編號、名稱或別名"),
			}, "card"),
			Handler: func(args map[string]any) (any, error) {
				ident := argStr(args, "card")
				if ident == "" {
					return nil, fmt.Errorf("缺少 card 參數")
				}
				return api.Card(ident)
			},
		},
		{
			Name: "tos_get_skill",
			Description: "取得技能完整資料：效果、詳細說明、CD、功能標籤、持有卡片。" +
				"技能名稱可為主動技、隊長技或敵人技能（如「首消水符石盾」）。",
			InputSchema: obj(map[string]any{
				"skill": strProp("技能名稱"),
				"kind":  strProp("技能類型：active | leader | enemy | team（可省略）"),
			}, "skill"),
			Handler: func(args map[string]any) (any, error) {
				name := argStr(args, "skill")
				if name == "" {
					return nil, fmt.Errorf("缺少 skill 參數")
				}
				return api.Skill(name, argStr(args, "kind"))
			},
		},
		{
			Name: "tos_get_stage",
			Description: "取得關卡完整資料：分類、體力、層數、入場限制、系列、獎勵，以及逐波敵人（HP/ATK/DEF/CD/屬性）" +
				"與每一波的敵人技能（自動解析效果說明）。為攻略關卡的第一步。",
			InputSchema: obj(map[string]any{
				"stage": strProp("關卡名稱或維基頁面名（可模糊）"),
			}, "stage"),
			Handler: func(args map[string]any) (any, error) {
				name := argStr(args, "stage")
				if name == "" {
					return nil, fmt.Errorf("缺少 stage 參數")
				}
				return api.Stage(name, 10)
			},
		},
		{
			Name: "tos_list_stages",
			Description: "列出關卡（不含波次）：可依分類（地獄級/夢魘級/雙週/公會任務…）過濾，" +
				"或用 since 取得最近更新的關卡（資料庫每次爬取會刷新更新時間），用於掌握每週新關卡。",
			InputSchema: obj(map[string]any{
				"category": strProp("關卡分類，可為子字串（如 地獄）"),
				"since":    strProp("只列出此時間後更新者（RFC3339，如 2026-12-01T00:00:00Z）"),
				"limit":    intProp("結果上限（預設 30）"),
			}),
			Handler: func(args map[string]any) (any, error) {
				return api.Stages(argStr(args, "category"), argStr(args, "since"), argInt(args, "limit", 30))
			},
		},
		{
			Name: "tos_enemy_skills",
			Description: "檢索敵人技能（敵技）：以關鍵字比對名稱/效果/詳細說明，或以 family 精確過濾家族。" +
				"用於確認敵技全名與機制原文。",
			InputSchema: obj(map[string]any{
				"query":  strProp("關鍵字（如 中毒、拼圖）"),
				"family": strProp("敵技家族名稱（如 屬性符石盾）"),
				"limit":  intProp("結果上限（預設 20）"),
			}),
			Handler: func(args map[string]any) (any, error) {
				return api.EnemySkills(argStr(args, "query"), argStr(args, "family"), argInt(args, "limit", 20))
			},
		},
		{
			Name: "tos_counters",
			Description: "解盾對照查詢：給定敵技名稱或家族（可模糊），回傳機制說明、硬解（可破解的卡片功能標籤與範例卡片）、" +
				"軟解策略（打法思路）與家族成員。組隊解盾的核心工具。",
			InputSchema: obj(map[string]any{
				"enemy": strProp("敵技名稱、家族或關鍵字（如 首消水符石盾、拼圖盾、中毒）"),
				"limit": intProp("命中上限（預設 10）"),
			}, "enemy"),
			Handler: func(args map[string]any) (any, error) {
				q := argStr(args, "enemy")
				if q == "" {
					return nil, fmt.Errorf("缺少 enemy 參數")
				}
				return api.Counters(q, argInt(args, "limit", 10))
			},
		},
		{
			Name: "tos_find_cards_by_tag",
			Description: "依功能標籤找出卡片（標籤可為中文名或 slug，如 固定版面、解鎖、無視拼圖盾）。" +
				"用於回答「有哪些卡可以解這個盾／提供這個功能」。",
			InputSchema: obj(map[string]any{
				"tag":   strProp("標籤中文名或 slug"),
				"limit": intProp("結果上限（預設 20）"),
			}, "tag"),
			Handler: func(args map[string]any) (any, error) {
				tag := argStr(args, "tag")
				if tag == "" {
					return nil, fmt.Errorf("缺少 tag 參數")
				}
				return api.CardsByTag(tag, argInt(args, "limit", 20))
			},
		},
		{
			Name: "tos_render_image",
			Description: "把卡片、敵人技能或關卡渲染成攻略圖卡（SVG，可加 PNG），寫入輸出目錄並以 manifest 記錄資料版本與內容雜湊；" +
				"相同資料重複呼叫會回傳快取。卡片嵌入維基角色圖，關卡嵌入 BOSS 代表圖（抓不到時改用屬性色塊）。" +
				"輸出目錄可用環境變數 TOS_IMG_DIR 指定（預設 assets/generated）。",
			InputSchema: obj(map[string]any{
				"kind":  strProp("card | enemy | stage"),
				"key":   strProp("卡片編號、名稱或別名；敵技名稱；或關卡名稱"),
				"force": map[string]any{"type": "boolean", "description": "即使資料未變也重新生成（會重新抓角色圖／代表圖）"},
				"image": map[string]any{"type": "boolean", "description": "卡片／關卡是否嵌入維基圖片（預設 true；false 改用屬性色塊）"},
				"png":   map[string]any{"type": "boolean", "description": "同時輸出 PNG（需本機有 rsvg-convert／Inkscape 或 Chrome／Edge／Firefox）"},
			}, "kind", "key"),
			Handler: func(args map[string]any) (any, error) {
				kind := argStr(args, "kind")
				if kind != "card" && kind != "enemy" && kind != "stage" {
					return nil, fmt.Errorf("kind 只能是 card、enemy 或 stage")
				}
				key := strings.TrimSpace(argStr(args, "key"))
				if key == "" {
					return nil, fmt.Errorf("缺少 key 參數")
				}
				force, _ := args["force"].(bool)
				withImage := true
				if v, ok := args["image"].(bool); ok {
					withImage = v
				}
				png, _ := args["png"].(bool)
				return api.Render(kind, key, toolapi.RenderOptions{
					OutDir: os.Getenv("TOS_IMG_DIR"), Force: force, WithImage: withImage, PNG: png,
				})
			},
		},
		{
			Name: "tos_extreme_rank",
			Description: "極限通關彙整排行（來源：巴哈神魔板「通關隊長彙整」串與其 Google 試算表投稿）。" +
				"可查單一關卡的隊長／成員／出場統計排行、全域隊長排行，或某張卡出現過的關卡。" +
				"排行以實際投稿的極限通關隊伍為準；同名挑戰任務會挑彙整資料最多的月份。",
			InputSchema: obj(map[string]any{
				"stage":  strProp("關卡名稱或編號（可模糊）"),
				"global": boolProp("true＝全域隊長排行（依通關關卡數）"),
				"card":   intProp("卡片編號：查此卡作為隊長或成員出現的關卡"),
				"limit":  intProp("筆數（預設 20）"),
			}),
			Handler: func(args map[string]any) (any, error) {
				limit := argInt(args, "limit", 20)
				if global, _ := args["global"].(bool); global {
					rows, err := api.DB.ExtremeGlobalLeaderRank(limit)
					if err != nil {
						return nil, err
					}
					return map[string]any{"mode": "global", "leaders": rows}, nil
				}
				if cardID := argInt(args, "card", 0); cardID > 0 {
					rows, err := api.DB.ExtremeCardStages(int64(cardID), limit)
					if err != nil {
						return nil, err
					}
					return map[string]any{"mode": "card", "card_id": cardID, "stages": rows}, nil
				}
				stageArg := strings.TrimSpace(argStr(args, "stage"))
				if stageArg == "" {
					return nil, fmt.Errorf("請提供 stage，或 global=true、card")
				}
				stage, err := resolveStageArg(api.DB, stageArg)
				if err != nil {
					return nil, err
				}
				teams, err := api.DB.ExtremeTeamsForStage(stage.ID)
				if err != nil {
					return nil, err
				}
				leaders, err := api.DB.ExtremeLeaderRank(stage.ID, limit)
				if err != nil {
					return nil, err
				}
				members, err := api.DB.ExtremeMemberRank(stage.ID, limit)
				if err != nil {
					return nil, err
				}
				stats, err := api.DB.ExtremeStatsForStage(stage.ID, limit)
				if err != nil {
					return nil, err
				}
				return map[string]any{
					"mode": "stage", "stage": stage, "team_count": len(teams),
					"leaders": leaders, "members": members, "stats": stats,
				}, nil
			},
		},
		{
			Name: "tos_checkup_profile",
			Description: "讀取已匯入本機的健檢中心背包快照：玩家暱稱、卡片數、滿等張數與卡片清單（含等級／技能／昇華）。" +
				"需先由使用者在終端機執行 tos-tool checkup login 與 tos-tool checkup import（驗證碼只在使用者手上）。",
			InputSchema: obj(map[string]any{
				"uid":   intProp("玩家 UID（預設登入帳號）"),
				"limit": intProp("顯示卡片數（預設 30，最大 200）"),
			}),
			Handler: func(args map[string]any) (any, error) {
				return mcpCheckupProfile(api, int64(argInt(args, "uid", 0)), argInt(args, "limit", 30))
			},
		},
		{
			Name: "tos_checkup_rank",
			Description: "個人化極限通關排行：把玩家背包與指定關卡的彙整隊伍比對，回傳「投稿列出的卡片皆持有」的隊長／隊伍、" +
				"以及缺卡最少的隊長與缺哪幾張。戰友不計入需求（可借用）。投稿常只列關鍵卡片，" +
				"card_count 是投稿張數、record_complete 才表示列滿 4 名隊員；需先匯入背包。",
			InputSchema: obj(map[string]any{
				"stage": strProp("關卡名稱或編號"),
				"uid":   intProp("玩家 UID（預設登入帳號）"),
				"top":   intProp("每位隊長保留的隊伍數（預設 2）"),
			}, "stage"),
			Handler: func(args map[string]any) (any, error) {
				stageArg := strings.TrimSpace(argStr(args, "stage"))
				if stageArg == "" {
					return nil, fmt.Errorf("缺少 stage 參數")
				}
				return mcpCheckupRank(api, stageArg, int64(argInt(args, "uid", 0)), argInt(args, "top", 2))
			},
		},
		{
			Name: "tos_checkup_popular",
			Description: "健檢中心全體玩家統計：常用隊長（leaders）、某隊長的常見隊員（members）、" +
				"建議通關關卡（floors）與某關卡的建議隊伍（teams）。免登入即可使用；" +
				"回傳的 count 欄位是名次（1＝最常用，同分同名次），不是使用次數。",
			InputSchema: obj(map[string]any{
				"action":    strProp("leaders | members | floors | teams"),
				"leader_id": intProp("members 用：隊長卡片編號"),
				"floor_id":  intProp("teams 用：關卡 floorId（可由 floors 取得）"),
				"limit":     intProp("筆數（預設 20）"),
			}, "action"),
			Handler: func(args map[string]any) (any, error) {
				action := strings.TrimSpace(argStr(args, "action"))
				switch action {
				case "leaders", "members", "floors", "teams":
				default:
					return nil, fmt.Errorf("action 只能是 leaders、members、floors 或 teams")
				}
				return mcpCheckupPopular(api, action,
					int64(argInt(args, "leader_id", 0)), int64(argInt(args, "floor_id", 0)),
					argInt(args, "limit", 20))
			},
		},
		{
			Name: "tos_db_stats",
			Description: "資料庫概況：卡片/技能/關卡/標籤數量、各類技能分佈、最近爬取時間（資料新鮮度）。" +
				"在回答前確認資料是否足以支撐問題時使用。",
			InputSchema: obj(map[string]any{}),
			Handler: func(args map[string]any) (any, error) {
				return api.Stats()
			},
		},
	}
}

// ───────────────────────── 健檢中心工具輔助 ─────────────────────────

// mcpCheckupUID 決定要操作的玩家：明確指定優先，其次登入狀態。
func mcpCheckupUID(uid int64) (int64, error) {
	if uid > 0 {
		return uid, nil
	}
	s, err := checkup.LoadSession()
	if err != nil {
		return 0, fmt.Errorf("尚未登入健檢中心，且未指定 uid；請使用者先執行 tos-tool checkup login --uid <UID> 與 tos-tool checkup import")
	}
	return s.UID, nil
}

func mcpCheckupProfile(api *toolapi.API, uid int64, limit int) (any, error) {
	uid, err := mcpCheckupUID(uid)
	if err != nil {
		return nil, err
	}
	prof, err := api.DB.CheckupProfile(uid)
	if err != nil {
		return nil, fmt.Errorf("找不到 UID %d 的背包快照（先執行 tos-tool checkup import）", uid)
	}
	if limit <= 0 {
		limit = 30
	}
	if limit > 200 {
		limit = 200
	}
	cards := append([]db.CheckupCard(nil), prof.Cards...)
	sort.SliceStable(cards, func(i, j int) bool {
		if cards[i].Star != cards[j].Star {
			return cards[i].Star > cards[j].Star
		}
		return cards[i].CardID > cards[j].CardID
	})
	levelMax := 0
	for _, c := range prof.Cards {
		if c.LevelMax {
			levelMax++
		}
	}
	n := len(cards)
	if n > limit {
		n = limit
	}
	return map[string]any{
		"player": prof.Player, "card_count": len(prof.Cards), "level_max": levelMax,
		"shown": n, "cards": cards[:n],
	}, nil
}

func mcpCheckupRank(api *toolapi.API, stageArg string, uid int64, top int) (any, error) {
	uid, err := mcpCheckupUID(uid)
	if err != nil {
		return nil, err
	}
	prof, err := api.DB.CheckupProfile(uid)
	if err != nil {
		return nil, fmt.Errorf("找不到 UID %d 的背包快照（先執行 tos-tool checkup import）", uid)
	}
	stage, err := resolveStageArg(api.DB, stageArg)
	if err != nil {
		return nil, err
	}
	teams, err := api.DB.ExtremeTeamsForStage(stage.ID)
	if err != nil {
		return nil, err
	}
	if len(teams) == 0 {
		return nil, fmt.Errorf("關卡 %s（stage %d）尚無極限通關彙整資料", stage.Name, stage.ID)
	}
	if top <= 0 {
		top = 2
	}
	owned := checkup.OwnedByCardID(prof.Cards)
	buildable, lacking := checkup.RankStage(teams, owned, top)
	var ids []int64
	for _, g := range append(append([]checkup.LeaderCoverage{}, buildable...), lacking...) {
		ids = append(ids, g.LeaderCardID)
		for _, t := range g.Teams {
			if t.HelperCardID > 0 {
				ids = append(ids, t.HelperCardID)
			}
			for _, r := range t.Required {
				ids = append(ids, r.CardID)
			}
		}
	}
	levelMax := 0
	for _, c := range owned {
		if c.LevelMax {
			levelMax++
		}
	}
	fullTeams := 0
	for _, g := range buildable {
		fullTeams += g.FullTeams
	}
	return map[string]any{
		"stage": stage, "uid": uid, "card_count": len(owned), "level_max": levelMax,
		"team_count": len(teams), "full_teams": fullTeams,
		"buildable": buildable, "lacking": lacking,
		"names": checkupNameMap(api, ids),
	}, nil
}

func mcpCheckupPopular(api *toolapi.API, action string, leaderID, floorID int64, limit int) (any, error) {
	// popular 端點不需要登入；未登入也能查全體玩家的常用隊長與建議組合。
	client := newCheckupPopularClient()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if limit <= 0 {
		limit = 20
	}
	switch action {
	case "leaders":
		leaders, err := withCheckupRefresh(ctx, client, nil, func() ([]checkup.PopularLeader, error) {
			return client.PopularLeaders(ctx)
		})
		if err != nil {
			return nil, err
		}
		// count 欄位是名次（1＝最常用），由小到大排序。
		sort.SliceStable(leaders, func(i, j int) bool { return leaders[i].Rank < leaders[j].Rank })
		ids := make([]int64, len(leaders))
		for i, l := range leaders {
			ids[i] = l.CardID
		}
		if len(leaders) > limit {
			leaders = leaders[:limit]
		}
		return map[string]any{
			"popular_leaders": leaders,
			"names":           checkupNameMap(api, ids),
			"rank_note":       "count 欄位是名次（1＝最常用），不是使用次數",
		}, nil
	case "members":
		if leaderID <= 0 {
			return nil, fmt.Errorf("members 需要 leader_id")
		}
		members, err := withCheckupRefresh(ctx, client, nil, func() ([]checkup.PopularMember, error) {
			return client.PopularMembers(ctx, leaderID)
		})
		if err != nil {
			return nil, err
		}
		sort.SliceStable(members, func(i, j int) bool { return members[i].Rank < members[j].Rank })
		var ids []int64
		for _, m := range members {
			ids = append(ids, m.IDs...)
		}
		if len(members) > limit {
			members = members[:limit]
		}
		return map[string]any{
			"leader_id":       leaderID,
			"popular_members": members,
			"names":           checkupNameMap(api, ids),
			"rank_note":       "count 欄位是名次（同分同名次），不是使用次數",
		}, nil
	case "floors":
		floors, err := withCheckupRefresh(ctx, client, nil, func() ([]checkup.PopularFloor, error) {
			return client.PopularFloors(ctx)
		})
		if err != nil {
			return nil, err
		}
		if len(floors) > limit {
			floors = floors[:limit]
		}
		return map[string]any{"popular_floors": floors}, nil
	default: // teams
		if floorID <= 0 {
			return nil, fmt.Errorf("teams 需要 floor_id（可由 action=floors 取得）")
		}
		teams, err := withCheckupRefresh(ctx, client, nil, func() ([]checkup.PopularTeam, error) {
			return client.PopularTeams(ctx, floorID)
		})
		if err != nil {
			return nil, err
		}
		var ids []int64
		for _, t := range teams {
			ids = append(ids, t.Team...)
		}
		if len(teams) > limit {
			teams = teams[:limit]
		}
		return map[string]any{"floor_id": floorID, "popular_teams": teams, "names": checkupNameMap(api, ids)}, nil
	}
}

// checkupNameMap 把卡片編號對到名稱（輸出給 LLM 讀）。
func checkupNameMap(api *toolapi.API, ids []int64) map[int64]string {
	out := map[int64]string{}
	names, err := api.DB.CardsByIDs(ids)
	if err != nil {
		return out
	}
	for id, c := range names {
		out[id] = c.Name
	}
	return out
}
