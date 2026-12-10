package main

import (
	"fmt"
	"os"
	"strconv"
	"strings"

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
5. 需要圖卡時呼叫 tos_render_image（kind=card|enemy|stage），回傳 SVG 路徑、資料版本與內容雜湊；卡片會嵌入維基角色圖。`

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
			Description: "把卡片、敵人技能或關卡渲染成攻略圖卡（SVG），寫入輸出目錄並以 manifest 記錄資料版本與內容雜湊；" +
				"相同資料重複呼叫會回傳快取。卡片嵌入維基角色圖，關卡嵌入 BOSS 代表圖（抓不到時改用屬性色塊）。" +
				"輸出目錄可用環境變數 TOS_IMG_DIR 指定（預設 assets/generated）。",
			InputSchema: obj(map[string]any{
				"kind":  strProp("card | enemy | stage"),
				"key":   strProp("卡片編號、名稱或別名；敵技名稱；或關卡名稱"),
				"force": map[string]any{"type": "boolean", "description": "即使資料未變也重新生成（會重新抓角色圖／代表圖）"},
				"image": map[string]any{"type": "boolean", "description": "卡片／關卡是否嵌入維基圖片（預設 true；false 改用屬性色塊）"},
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
				return api.RenderImageOpt(kind, key, os.Getenv("TOS_IMG_DIR"), force, withImage)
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
