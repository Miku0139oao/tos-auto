package main

import (
	"context"
	"fmt"
	"math"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Miku0139oao/tos-auto/internal/checkup"
	"github.com/Miku0139oao/tos-auto/internal/db"
	"github.com/Miku0139oao/tos-auto/internal/extreme"
	"github.com/Miku0139oao/tos-auto/internal/mcp"
	"github.com/Miku0139oao/tos-auto/internal/refresh"
	"github.com/Miku0139oao/tos-auto/internal/toolapi"
)

// mcpInstructions 會隨 initialize 回應送給 client（LLM 的系統提示補充）。
const mcpInstructions = `神魔之塔攻略資料庫（資料來自繁體中文維基、巴哈神魔板與 tos-tools 社群資料，每週增量更新）。
使用建議：
1. 先 tos_get_stage / tos_search 確認關卡、敵技正確名稱；tos_get_stage 已自動附帶整關摘要 briefing（所需解盾標籤、建議時光牌、雙血／隨機／起結有序警告）與 scene_skills 場景技。官方偶爾會在版本號不變時臨時調整關卡（波次敵技、敵人配置），tos_get_stage 的 official_adjustments 會列近半年的偵測紀錄——有此欄位時以官方調整為準並提醒使用者「關卡近期被官方調整過」。
2. 以 tos_counters 查詢敵技破解手段：結果同時涵蓋主動／隊長解盾（counter_cards）、**隊伍技解盾（team_skill_counters，必核對 activate 發動條件）**、**時光牌對策（time_card_counters／time_cards）**與**龍刻／武裝對策（dragonware_counters／dragonware）**。支援「始終盾 / 紅綠燈」「禁消」「加護珠」「聖果」「兩相消耗 / 機制殺」「%盾」等玩家統稱。
3. 以 tos_find_cards_by_tag / tos_search 找出實際可用的卡片、時光牌（kind=chronon）或龍刻武裝（kind=dragonware）；tos_get_card 會自動附上 variants（同角色高星／現代變體提醒）、synergy（進化／變身／合體／切換形態 switch_forms／造型／羈絆／推薦龍刻）、transformed_skills、已解析的 dragonware 詳情與適配 time_cards。
4. 神魔戰術校準與攻略推理規則：
   - **組隊預設允許重複成員（複製人）**：隊員格可重複放入同一編號／同名卡片；僅在關卡 limit_text／場景技明寫「不可有重複成員」或隊長／隊伍技明寫「沒有重複成員」時才禁止。戰友主動技一律可開；隊伍技「作隊長」與「作隊長及戰友」須逐條核對。
   - **純系列優先**：推薦或組成隊伍時，預設先組「純系列」（全隊同一系列／同一合作體系，含同合作系列的不同子池），先從隊長所屬系列找隊員與解盾卡。只有純系列內確實無法滿足關卡入場限制（限屬性／種族等）或解盾需求（缺關鍵解盾／傷害不足）時，才外借不同系列、特性或非同體系的卡，並標明哪幾張是外借、為何非借不可。
   - **攻略推理三步驟「條件盤點 → 策略枚舉 → 取捨」**：(1) 先列出隊伍中每張卡的隊伍技與主動技（**務必核對多選一選項與條件式分支**，如 #11330 夢魘狂三「刻刻帝」的「十二之彈」在全隊【約會大作戰】＋隊中狂三**含施放者本身共 3 張**即達 10%＋30%×3＝100% 總生命力消耗；僅刻印減耗才採自身除外，且須刻印 ≥6）的觸發條件與資源代價，標註已滿足／可滿足／不可滿足；(2) 對每一波關鍵敵技枚舉可用對策（隊伍技／主動技／戰友／龍刻／時光牌／手轉）並說明代價與風險（如刻印・EP 消耗、深淵滅襲等）再選路線；(3) **斷言「做不到」前必須複檢是否漏掉複製人、主動技選項或替代方案**，結論附卡／技 ID 依據，不確定處標「待確認」並可直接問使用者。
   - 絕對核對卡號、卡名、技能與發動條件，不可憑記憶捏造；破防不等於無視強化／拼圖／連擊／形狀盾。
   - **兩相消耗／機制殺 vs 反饋傷害**：兩相消耗／敵攻消耗是機制殺（傳統減傷與意志無效），需靠「敵技減傷至 0」或「無視兩相消耗」（如 #11307/#11308 黑金伊登）；不可與反饋傷害（防反饋／硬減傷／意志）混為一談。毒蝕／不朽聖果同樣為 #11307/#11308 隊伍技獨佔無視對象。
   - **加護符石盾**：須以「添加／轉化／掉落為加護符石」技能補充加護珠數量（避免帶會引爆加護符石的技能），或以無視加乘及敵人技能硬解。
   - 時光牌每隊限 1 張（最高 3★、L5 數值與 FP 消耗為準）。
   - 無縫技能循環必須實際確認冷卻 CD／EP 與跳技來源；雙血／三血與「隨機」波次不可誤當成同場多敵。
   - 「起結有序（紅綠燈）」需依指示起手與停珠順序，或改用無視起結有序／對應時光牌處理。
5. 需要圖卡時呼叫 tos_render_image（kind=card|enemy|stage），會回傳 PNG 並附上圖檔本體（MCP image content；支援的 client 會直接顯示圖卡），同時附 SVG 路徑、資料版本與內容雜湊。卡片會嵌入維基角色圖。png:false 可只取 SVG；轉檔不可用或失敗時自動改附 SVG，原因記在 png_error。
6. 需要「實際通關隊伍」時用 tos_extreme_rank（巴哈「通關隊長彙整」串＋第一樓連結的 Google 試算表投稿；背景每 5 分鐘會把新回文同步進資料庫，通常不需手動刷新）。同名挑戰任務每月各一筆，直接用 stage_id 最準（refresh 回傳的 thread.stage_id 以字串傳；用名稱查會挑彙整資料最多的月份）。回傳含 team_count、leaders／members／stats 排行與 threads（來源彙整串及 fetched_at 更新時間）。**數字口徑限制**：leaders 是各卡擔任隊長的投稿紀錄數——一般彙整按隊長排序，同一隊長可能因特殊分組（純種族／單隊長／雙隊長等，見 group_label／team_type）或不同打法被獨立收錄多筆；members 是含該卡的投稿隊伍數（隊長、隊員、戰友每隊每卡只算一次）；stats 是試算表「出場統計」分頁次數。這些都只代表「這一關的巴哈彙整投稿樣本」，只說明這張卡在這關的投稿裡出現幾次（例如適合這關），不代表全遊戲人氣、強度或持有率——不可據此說某卡「幾乎沒人用」「冷門」或「主流」；要談全遊戲常用度請用 global=true（依通關關卡數，仍僅限極限通關投稿）或 tos_checkup_popular，並說明口徑與樣本限制。要知道「誰打過／用什麼隊伍」時帶 teams=true 附隊伍明細（樓層 floor、floor_author＝該樓巴哈回文作者、隊長／成員／戰友與卡名、時光牌、隊伍類型），或 team_card=<卡片編號> 只看含該卡的隊伍。leaders／members 排行只列前 limit 名（預設 20），沒列在榜上不代表沒出場——查特定卡片是否出現在這關用 team_card=<卡片編號>（不受排行截斷影響），查該卡出現過的關卡用 card=<卡片編號>（超過 limit 會標 truncated 與 note），或調高 limit（上限 200）。team_count=0 只代表目前沒有入庫的投稿：新開關卡可能尚未同步、或該關沒有彙整串，不可只憑 0 隊斷言沒有人通關——先用 tos_forum_search 查該關「彙整」串回文，並可用 tos_extreme_refresh thread=討論串編號或網址 即時補抓（本機模式可直接用 thread 或 keyword 匯入；託管遠端服務上 thread 模式開放所有使用者、同串 5 分鐘內不重複抓，keyword 全量匯入限管理員），再查 tos_extreme_rank。refresh 會等到抓取完成才回傳；updated=false 表示有錯誤（見 summary.errors；thread.error 標示試算表抓取失敗的串）；thread.status=no_sheet／no_stage 表示該串沒有試算表或關卡尚未對位，rank 查不到，需先更新關卡資料。**回文可能比試算表新**：試算表由串主更新、通常晚於回文。threads[] 若帶 new_reply_count／new_replies（比已入庫隊伍最後樓層更新的回文摘要：樓層、作者、時間、內容），代表可能有尚未入表的投稿——被問「有沒有某卡通關紀錄／最新通關隊伍」而排行或 team_card 查無時，不可直接回答沒有：先比對 new_replies，必要時 tos_forum_get thread=<thread_id> live=true 讀最新回文（或 tos_extreme_refresh thread=<thread_id> 重抓試算表），以回文為準並標注樓層與時間。
7. 背包健檢（checkup login／import）：用 tos_checkup_profile 看背包，支援 attr／race／tag／min_star／query 過濾（高星過多時請帶條件篩選，避免 6★ 核心隊員被 limit 截斷）；tos_checkup_rank 會比對進化／切換形態／造型等效卡（matched_id／match_kind="equiv"）、納入金變身後形態與隊伍技標籤進行缺卡替代候選推薦（substitutes，同系列候選優先 same_series），並檢核純色／純種族／雙隊長／指定隊員等隊伍技條件（activation_warnings）；tos_checkup_popular 查常用隊長與建議組合（免登入；count 是名次不是次數）。驗證碼只在使用者手上，勿代為登入。
8. 社群知識（巴哈神魔板，本機已收錄文章）：玩家黑話用語先查 tos_terms；轉珠／組隊技巧、當前版本玩法與隊伍類型、活動攻略心得用 tos_forum_search 檢索、tos_forum_get 讀第一樓全文與已收錄回文（reply_posts，floor 為樓層）。查「某卡／某隊長能不能過某關」時先找該關的「通關隊長彙整」串（標題含「彙整」）：這類串的通關紀錄在回文裡、以卡片編號記載（如「11201/54/1 排行」），搜尋會自動把角色名展開為卡片編號（expanded_card_ids；以上展開與「先 AND 精確、無結果才 OR」只適用預設 DB 模式）；reply_posts 為空時用 tos_forum_refresh thread=<編號> 補抓（抓全部回文）。板上新文章或查無資料時，先用 tos_forum_refresh（同步、可取消，每次 0.6～0.8 秒／串，預設只抓最新幾頁）再查；站內查無結果、或使用者提到站內還沒收錄的新詞／新簡稱／新卡／新活動／剛發的文時，可帶 live=true 直接即時查巴哈站內搜尋（tos_forum_search；回傳摘要片段與總筆數，不寫入站內資料庫；live 直接把原關鍵字送巴哈，不展開卡號、不做 OR 退回（多詞由站方寬鬆比對、任一詞命中即列入），query 上限 80 字；type 改以子板名稱包含比對；標題與回文都會命中，article_type=reply 時 floor 為樓層、related=true 是同串其他命中），再用 tos_forum_get（thread=編號，live=true）即時讀該串第一樓與回文（所有使用者可用，結果快取 60 秒、自動節流；非「彙整」串預設只抓回文第一頁並標 replies_partial=true，要更多頁須帶 all_replies=true 或 max_pages>1，回文最多 30 頁）——不清楚社群說法時就即時去抓確認，不要憑猜測硬湊或擅自對應。社群內容是玩家觀點、新舊混雜：機制與數值以 tos_get_stage／tos_counters 為準，引用時標注新舊（文章時間、術語的現行／歷史分類）。
9. 隊伍技（維基 DB 未收錄，本機 team_skills 由 tos-tools 社群資料補上）：組隊或解盾前先 tos_team_skill card=<隊長或關鍵成員> 讀原文與發動條件，或 query=<關鍵字>（檢索結果會合併同內容技能，代表卡取現行版本、其他卡列 also_on）。隊伍技常在條件成立時內建解掉多個盾——先確認哪些盾已被隊伍技解決，避免重複配卡；發動條件（隊長／戰友／成員／系列）必須逐條核對，tos_get_card 也會附帶 team_skills 與相關筆記。
10. 自我學習：學到新知識、發現資料有誤、或使用者親自確認了某件事時，用 tos_remember 寫入（kind/key/text；使用者確認設 status=confirmed，來源會自動標日期）；回答前可用 tos_recall 召回先前的筆記，避免重複犯錯。tos_get_card 會自動附上與該卡相關的筆記。筆記是本機累積的知識，非官方資料，衝突時仍以遊戲內文字為準。
11. 召喚師等級／經驗計算用 tos_level_calc（巴哈 TW2417「召喚師等級/公會任務計算機」試算表 v2.7，1–2000 等）：升到目標等級或隊伍空間的所需場次、體力、需回體次數（約，已扣升等回體）、打 N 場會到幾等、單場經驗加成（公會等級／Terry／經驗瓶）與等級的體力上限／隊伍空間查詢。回體次數是約數；1801 等以上的體力上限與隊伍空間為推估值。
12. 官方消息（神魔之塔官網公告：每週「慶祝活動」、新聞稿、版本更新、遊戲新聞、綜合公告等全部官方分類）用 tos_official_news：預設讀站內資料庫——不帶 id 列出最新消息（category／query／since／limit 篩選），帶 id 讀單篇全文。回應會附資料更新時間：站內資料庫查詢有 data_synced_at（台灣時間）、data_synced_ago（距今多久）、data_synced_age_minutes、data_full_synced_at（最近一次完整對帳）；live:true 有 fetched_at（即時查詢時間）——可用 data_synced_at／fetched_at 向使用者說明資料時效，並據 data_synced_ago 判斷要不要即時查。資料庫依官方發佈時段排程同步（週四 17:00 新聞稿、週五 18:00 前後慶祝活動等；週末幾乎不發文），多數時間已是最新；當 data_synced_ago 已明顯過時（例如距上次同步數小時、可能已過官方發佈時段）、或使用者問「剛剛／今天」發佈、可能尚未入庫的最新資料時才帶 live:true（直接呼叫官方公開 API，1 個請求、60 秒快取、自動節流）——由你依使用者問題判斷是否值得即時查詢，平常不要帶。使用者問本週慶祝活動、最新版本更新、新角色／關卡／合作活動或維護公告時先查這裡；引用時附上 url 原文連結並說明出自官網公告（日期為台灣時間 UTC+8）。`

// extremeCountsMeaning 說明 tos_extreme_rank 各排行數字的口徑，避免模型把單一關卡的
// 彙整投稿次數當成全遊戲人氣／強弱，或把同一隊長的多筆分組紀錄當成使用人數。
// 使用者確認（2026-12-15）：一般彙整按隊長排序；一個隊長編號會因特殊分組（純種族／
// 單隊長／雙隊長等）或不同打法被獨立收錄多筆；曼陀羅 45 這類數字只是該關出場次數。
const extremeCountsMeaning = "數字口徑：team_count 是這關入庫的投稿紀錄數；leaders 是各卡『擔任隊長』的投稿紀錄數（一般彙整按隊長排序，同一隊長可能因特殊分組如純種族／單隊長／雙隊長，見 group_label／team_type，或不同打法而被獨立收錄多筆，不等於使用人數）；members 是含該卡的投稿隊伍數（隊長、隊員、戰友每隊每卡只算一次）；stats 是試算表『出場統計』分頁的卡片次數。以上都只反映『這一關的巴哈彙整投稿樣本』，會受投稿意願、關卡難度與特殊分組影響，只代表這張卡在這關的投稿裡出現幾次（例如適合這關），不代表全遊戲人氣、強度或持有率，不可據此說某卡『幾乎沒人用』、『冷門』或『主流』。要談全遊戲常用度請用 global=true（依通關關卡數，仍僅限極限通關投稿）或 tos_checkup_popular，並說明口徑與樣本限制。"

const extremeGlobalCountsMeaning = "數字口徑：stages 是該卡擔任隊長且已對位的通關關卡數（去重）；teams 是擔任隊長的投稿紀錄數（同一關卡可能因特殊分組或不同打法有多筆）。只涵蓋巴哈極限通關彙整投稿，不代表全體玩家使用率、卡片強度或持有率，不可據此斷言某卡『冷門』或『沒人用』；要談官方健檢常用隊長請用 tos_checkup_popular。"

const extremeCardCountsMeaning = "數字口徑：teams 是該卡（隊長／隊員／戰友）在該關入庫投稿中出現的隊伍數（每隊每卡只算一次），只反映巴哈極限通關彙整投稿樣本，不代表全遊戲人氣或強度。"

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

// argIdent 讀取識別參數（卡片／技能／關卡編號或名稱）：除字串外也接受 JSON 數字
// （LLM 看到搜尋結果的 "id": 1234 常原樣以 number 傳入），整數轉成十進位字串；
// 非字串／整數（含小數、bool、物件）回空字串，由呼叫端回「缺少 … 參數」。
func argIdent(args map[string]any, key string) string {
	switch v := args[key].(type) {
	case string:
		return strings.TrimSpace(v)
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) || v != math.Trunc(v) {
			return ""
		}
		return strconv.FormatInt(int64(v), 10)
	case int:
		return strconv.Itoa(v)
	case int64:
		return strconv.FormatInt(v, 10)
	}
	return ""
}

func argInt(args map[string]any, key string, def int) int {
	switch v := args[key].(type) {
	case float64:
		return int(v)
	case int:
		return v
	case int64:
		return int(v)
	case string:
		if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
			return n
		}
	}
	return def
}

// mcpTools 回傳所有暴露給 MCP client 的工具。
func mcpTools(api *toolapi.API) []mcp.Tool {
	tools := []mcp.Tool{
		{
			Name:     "tos_search",
			ReadOnly: true,
			Description: "全文檢索神魔之塔資料庫的卡片、技能、關卡、時光牌與龍刻／龍刻武裝。支援中文關鍵字（卡名／技能效果／隊伍技／社群統稱自動展開，如「始終盾」「強化突破」「流光牌」「破影魔刀」「#7157」）" +
				"以及屬性/種族/星數/空間過濾；時光牌可用官方編號（如「26」「26號」「#26」「時光牌26」）或社群簡稱查詢（人工策展：拉普牌、司牌、迴避牌、莎士比亞牌；另自動從巴哈回文語料（以通關彙整串為主）學到如司刻牌、普羅牌、曼陀羅牌等，refresh 時更新），編號與巴哈通關彙整的「時光牌編號」相同。" +
				"用於：確認名稱、找符合條件的卡片／時光牌／龍刻武裝、找含特定效果的技能。",
			InputSchema: obj(map[string]any{
				"query":    strProp("搜尋關鍵字（中文），可與過濾條件併用"),
				"kind":     strProp("限制類型：card | skill | stage | chronon | dragonware（預設全部；chronon 為時光牌、dragonware 為龍刻／武裝）"),
				"attr":     strProp("屬性：水/火/木/光/暗/無（僅作用於卡片）"),
				"race":     strProp("種族：人類/獸類/妖精類/龍類/神族/魔族/機械族"),
				"min_star": intProp("最低星數（僅卡片）"),
				"max_cost": intProp("最大隊伍空間（僅卡片）"),
				"limit":    intProp("結果上限（預設 15，最大 100）"),
			}),
			Handler: func(args map[string]any) (any, error) {
				query := strings.TrimSpace(argStr(args, "query"))
				kind := strings.TrimSpace(argStr(args, "kind"))
				if kind != "" && kind != "card" && kind != "skill" && kind != "stage" && kind != "chronon" && kind != "dragonware" && kind != "dragoncore" {
					return nil, fmt.Errorf("kind 只能是 card、skill、stage、chronon 或 dragonware")
				}
				// 只給 kind 未給 query：時光牌／龍刻武裝改為列出全部（與 query=時光牌／龍刻的
				// listAll 同一路徑），讓「想看有哪些時光牌」不必先猜關鍵字。
				if query == "" {
					switch kind {
					case "chronon":
						query = "時光牌"
					case "dragonware", "dragoncore":
						query = "龍刻"
					}
				}
				if query == "" &&
					argStr(args, "attr") == "" && argStr(args, "race") == "" &&
					argInt(args, "min_star", 0) == 0 && argInt(args, "max_cost", 0) == 0 {
					return nil, fmt.Errorf("請提供 query（或卡片過濾條件 attr / race / min_star / max_cost；kind=chronon／dragonware 可省略 query 直接列出全部）")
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
			Name:     "tos_get_card",
			ReadOnly: true,
			Description: "取得單一卡片完整資料：基本屬性與三圍、主動／隊長／隊伍技、同角色現代高星變體提醒（variants）、" +
				"進化／變身／合體／造型／羈絆／推薦龍刻（synergy）、適配時光牌（time_cards）與筆記。" +
				"輸入可為卡片編號（如 1234）、正式名稱或維基別名。",
			InputSchema: obj(map[string]any{
				"card": strProp("卡片編號、名稱或別名（也接受 JSON 數字與 id 參數）"),
			}, "card"),
			Handler: func(args map[string]any) (any, error) {
				ident := argIdent(args, "card")
				if ident == "" {
					// LLM 常原樣傳搜尋結果的 id 欄位（{"id": 11327}）；沿用 card 的解析。
					ident = argIdent(args, "id")
				}
				if ident == "" {
					return nil, fmt.Errorf("缺少 card 參數")
				}
				return api.Card(ident)
			},
		},
		{
			Name:     "tos_get_skill",
			ReadOnly: true,
			Description: "取得技能完整資料：效果、詳細說明、CD、功能標籤、持有卡片。" +
				"技能可為名稱（主動技、隊長技或敵人技能，如「首消水符石盾」）、數字編號（數字優先比對敵技維基編號：波次 es_ids／skill.src_id，查無才比對 skill.id）" +
				"或維基頁面式引用（場景技能/<編號>、敵人技能/<編號>、Template:WS…／Template:ES…）。",
			InputSchema: obj(map[string]any{
				"skill": strProp("技能名稱、敵技維基數字編號（es_ids）／技能 id，或場景技能/<編號> 等頁面式引用"),
				"kind":  strProp("技能類型：active | leader | enemy | team（可省略）"),
			}, "skill"),
			Handler: func(args map[string]any) (any, error) {
				name := argIdent(args, "skill")
				if name == "" {
					return nil, fmt.Errorf("缺少 skill 參數")
				}
				return api.Skill(name, argStr(args, "kind"))
			},
		},
		{
			Name:        "tos_get_stage",
			ReadOnly:    true,
			Description: "取得關卡完整資料：分類、體力、層數、入場限制、獎勵、逐波敵人與敵技解析，並附帶整關機制總覽（briefing：所需解盾標籤與注意事項）與場景技（scene_skills）。為攻略關卡的第一步。若波次線偵測到官方近期調整過此關（版本號不變時臨時改波次敵技／敵人配置，wiki 未必已跟上），會附 official_adjustments（偵測時間與一句話摘要）——此時以官方調整為準，並在攻略中提醒使用者。",
			InputSchema: obj(map[string]any{
				"stage": strProp("關卡數字編號（搜尋結果的 id）、關卡名稱或維基頁面名（可模糊）"),
			}, "stage"),
			Handler: func(args map[string]any) (any, error) {
				name := argIdent(args, "stage")
				if name == "" {
					return nil, fmt.Errorf("缺少 stage 參數")
				}
				return api.Stage(name, 10)
			},
		},
		{
			Name:     "tos_list_stages",
			ReadOnly: true,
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
			Name:     "tos_enemy_skills",
			ReadOnly: true,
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
			Name:     "tos_counters",
			ReadOnly: true,
			Description: "解盾對照查詢：給定敵技名稱、玩家統稱（如「紅綠燈」「始終盾」「禁消」「自爆」「強化突破」）或家族，" +
				"回傳主動／隊長解盾卡（counter_cards）、透過隊伍技解盾與發動條件（team_skill_counters）、" +
				"可直接處理的時光牌（time_card_counters／time_cards）與對策策略。組隊解盾的核心工具。",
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
			Name:     "tos_find_cards_by_tag",
			ReadOnly: true,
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
			Name:     "tos_render_image",
			ReadOnly: true,
			Timeout:  2 * time.Minute,
			Description: "把卡片、敵人技能或關卡渲染成攻略圖卡（SVG，可另出 PNG），寫入輸出目錄並以 manifest 記錄資料版本與內容雜湊；" +
				"相同資料重複呼叫會回傳快取。結果附上圖檔本體（MCP image content，支援的 client 直接顯示）：預設輸出 PNG 並優先附上（聊天等 client 顯示與下載都方便）；" +
				"png:false 或轉檔工具不可用時改附 SVG，轉檔失敗原因記在結果的 png_error。" +
				"卡片嵌入維基角色圖，關卡嵌入 BOSS 代表圖（抓不到時改用屬性色塊）。" +
				"輸出目錄可用環境變數 TOS_IMG_DIR 指定（預設 assets/generated）。",
			InputSchema: obj(map[string]any{
				"kind":  strProp("card | enemy | stage"),
				"key":   strProp("卡片編號、名稱或別名；敵技名稱；或關卡名稱"),
				"force": map[string]any{"type": "boolean", "description": "即使資料未變也重新生成（會重新抓角色圖／代表圖）"},
				"image": map[string]any{"type": "boolean", "description": "卡片／關卡是否嵌入維基圖片（預設 true；false 改用屬性色塊）"},
				"png":   map[string]any{"type": "boolean", "description": "是否輸出 PNG 並優先附上（預設 true；false 只附 SVG）"},
			}, "kind", "key"),
			ContextHandler: func(ctx context.Context, args map[string]any) (any, error) {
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
				png := true // MCP 預設出 PNG：聊天等 client 顯示與下載都比 SVG 方便
				if v, ok := args["png"].(bool); ok {
					png = v
				}
				select {
				case renderImageSem <- struct{}{}:
					defer func() { <-renderImageSem }()
				case <-ctx.Done():
					return nil, fmt.Errorf("圖卡生成逾時或已取消：%w", ctx.Err())
				}
				res, err := api.Render(kind, key, toolapi.RenderOptions{
					OutDir: os.Getenv("TOS_IMG_DIR"), Force: force, WithImage: withImage, PNG: png,
					Context: ctx,
				})
				if err != nil {
					return nil, err
				}
				// 圖檔本體以 MCP image content 一併回傳：PNG 優先（聊天等 client 顯示與
				// 下載都方便）；PNG 不存在、讀取失敗或超過上限時才退回 SVG。
				var images []mcp.ImageContent
				if res.PNGFile != "" {
					if pngData, perr := os.ReadFile(res.PNGFile); perr == nil && len(pngData) <= mcp.MaxToolImageBytes {
						images = append(images, mcp.ImageContent{MIMEType: "image/png", Data: pngData})
					} else if perr != nil && res.PNGError == "" {
						res.PNGError = "讀取 PNG 失敗：" + perr.Error()
					}
				}
				if len(images) == 0 {
					if data, rerr := os.ReadFile(res.File); rerr != nil {
						res.ImageError = "讀取 SVG 失敗：" + rerr.Error()
					} else if len(data) > mcp.MaxToolImageBytes {
						res.ImageError = fmt.Sprintf("SVG 超過 %d MiB，未隨結果附上", mcp.MaxToolImageBytes>>20)
					} else {
						images = append(images, mcp.ImageContent{MIMEType: "image/svg+xml", Data: data})
					}
				}
				if len(images) == 0 {
					return res, nil
				}
				return mcp.MediaResult{Result: res, Images: images}, nil
			},
		},
		{
			Name:     "tos_extreme_rank",
			ReadOnly: true,
			Description: "極限通關彙整排行（來源：巴哈神魔板「通關隊長彙整」討論串第一樓連結的 Google 試算表投稿；背景 cron 每 5 分鐘自動同步新回文，通常不需手動刷新）。" +
				"可查單一關卡的隊長／成員／出場統計排行與投稿隊伍明細、全域隊長排行，或某張卡出現過的關卡。" +
				"team_count 是該關投稿隊伍總數；threads 列出來源彙整串與更新時間（fetched_at）。" +
				"數字口徑與限制：leaders 是各卡擔任隊長的投稿紀錄數（一般彙整按隊長排序；同一隊長可能因特殊分組如純種族／單隊長／雙隊長，見 group_label／team_type，或不同打法而被獨立收錄多筆，不等於使用人數）；members 是含該卡的投稿隊伍數（隊長、隊員、戰友每隊每卡只算一次）；stats 是試算表「出場統計」分頁次數。這些都只反映「這一關的巴哈彙整投稿樣本」，只代表這張卡在這關出現幾次（例如適合這關），不代表全遊戲人氣、強度或持有率；不可據此說某卡「幾乎沒人用」「冷門」或「主流」，要談全遊戲常用度請用 global=true（依通關關卡數）或 tos_checkup_popular 並說明口徑與限制。" +
				"要知道「誰打過／用什麼隊伍」時帶 teams=true 附隊伍明細（樓層 floor、floor_author＝該樓巴哈回文作者、隊長／成員／戰友與卡名、時光牌、隊伍類型），或 team_card=<卡片編號> 只看含該卡的隊伍。" +
				"leaders／members 排行只列前 limit 名（預設 20），沒列在榜上不代表沒出場——查某張卡是否出現在這關請用 team_card=<卡片編號>，查該卡出現過的關卡用 card=<卡片編號>（超過 limit 會標 truncated 與 note），或調高 limit（上限 200）。" +
				"team_count=0 只代表目前沒有入庫的投稿：新開關卡可能尚未同步、或該關沒有彙整串；不可直接斷言沒有任何通關紀錄，先用 tos_forum_search 查該關「彙整」串回文，或用 tos_extreme_refresh thread=<彙整串編號或網址> 補抓後再查，並向使用者說明資料時效。" +
				"**回文可能比試算表新**：試算表由串主更新、通常晚於巴哈回文；threads[] 若帶 new_reply_count／new_replies（比已入庫隊伍最後樓層更新的回文：樓層、作者、時間、摘要），代表可能有尚未入表的投稿——使用者問「有沒有某卡通關紀錄／最新通關隊伍」而排行或 team_card 查無時，不可直接回答沒有：先比對 new_replies，必要時 tos_forum_get thread=<thread_id> live=true 讀最新回文全文（或 tos_extreme_refresh thread=<thread_id> 重抓試算表），以回文為準並標注樓層與時間。" +
				"同名挑戰任務會挑彙整資料最多的月份。",
			InputSchema: obj(map[string]any{
				"stage":     strProp("關卡名稱或編號：純數字視為編號（必須存在，查無此 ID 直接報錯）；其他字串以名稱模糊比對"),
				"global":    boolProp("true＝全域隊長排行（依通關關卡數）"),
				"card":      intProp("卡片編號：查此卡作為隊長或成員出現的關卡"),
				"teams":     boolProp("stage 模式可選：true＝附上投稿隊伍明細（樓層 floor、floor_author 巴哈回文作者、隊長／成員／戰友卡號與卡名、時光牌、隊伍類型）；筆數受 limit 限制（預設 20，上限 200）"),
				"team_card": intProp("stage 模式可選：只列隊伍明細中含此卡片編號（隊長／成員／戰友）的隊伍；設定即視同 teams=true"),
				"limit":     intProp("筆數（預設 20）：排行筆數與隊伍明細筆數共用"),
			}),
			Handler: func(args map[string]any) (any, error) {
				limit := argInt(args, "limit", 20)
				if limit <= 0 {
					limit = 20
				}
				if limit > 200 {
					limit = 200
				}
				if global, _ := args["global"].(bool); global {
					rows, err := api.DB.ExtremeGlobalLeaderRank(limit)
					if err != nil {
						return nil, err
					}
					return map[string]any{"mode": "global", "leaders": rows, "counts_meaning": extremeGlobalCountsMeaning}, nil
				}
				if cardID := argInt(args, "card", 0); cardID > 0 {
					// 多拿一筆判斷是否截斷：卡很熱門時關卡數可能超過預設 limit，
					// 不能讓呼叫端把「清單沒看到」誤當成「該卡沒在這關出場」。
					rows, err := api.DB.ExtremeCardStages(int64(cardID), limit+1)
					if err != nil {
						return nil, err
					}
					out := map[string]any{"mode": "card", "card_id": cardID, "stages": rows, "returned": len(rows), "counts_meaning": extremeCardCountsMeaning}
					if len(rows) > limit {
						rows = rows[:limit]
						out["stages"] = rows
						out["returned"] = len(rows)
						out["truncated"] = true
						out["note"] = fmt.Sprintf("此卡出場的關卡超過 %d 個，僅列前 %d 個（依隊伍數排序）；%s直接查特定關卡並用 team_card=%d。", limit, limit, extremeLimitHint(limit), cardID)
					}
					return out, nil
				}
				stageArg := strings.TrimSpace(argStr(args, "stage"))
				if stageArg == "" {
					// 接受 JSON 數字型別（例如 refresh 回傳的 stage_id）。
					if v, ok := args["stage"].(float64); ok {
						stageArg = strconv.FormatInt(int64(v), 10)
					}
				}
				if stageArg == "" {
					return nil, fmt.Errorf("請提供 stage，或 global=true、card")
				}
				var stage *db.StageBrief
				if id, perr := strconv.ParseInt(stageArg, 10, 64); perr == nil {
					// 數字輸入（含 stage_id 字串）只認關卡編號：查無此 ID 直接報錯，
					// 不可退回名稱模糊比對——否則 stage_id=0 會用 LIKE '%0%' 命中
					// 別關卡，靜默回傳另一串／另一月份的排行。
					if id <= 0 {
						return nil, fmt.Errorf("stage 編號需為正整數：%q", stageArg)
					}
					s, serr := api.DB.StageByID(id)
					if serr != nil {
						return nil, fmt.Errorf("找不到編號 %d 的關卡（可用關卡名稱查詢，或先更新關卡資料）", id)
					}
					stage = s
				} else {
					s, serr := resolveStageArg(api.DB, stageArg)
					if serr != nil {
						return nil, serr
					}
					stage = s
				}
				teams, err := api.DB.ExtremeTeamsForStage(stage.ID)
				if err != nil {
					return nil, err
				}
				// 多拿一筆判斷是否真的被 limit 截斷（筆數剛好等於 limit 時不算截斷）。
				leaders, err := api.DB.ExtremeLeaderRank(stage.ID, limit+1)
				if err != nil {
					return nil, err
				}
				members, err := api.DB.ExtremeMemberRank(stage.ID, limit+1)
				if err != nil {
					return nil, err
				}
				leadersTruncated, membersTruncated := false, false
				if len(leaders) > limit {
					leaders = leaders[:limit]
					leadersTruncated = true
				}
				if len(members) > limit {
					members = members[:limit]
					membersTruncated = true
				}
				rankTruncated := leadersTruncated || membersTruncated
				stats, err := api.DB.ExtremeStatsForStage(stage.ID, limit)
				if err != nil {
					return nil, err
				}
				out := map[string]any{
					"mode": "stage", "stage": stage, "team_count": len(teams),
					"leaders": leaders, "members": members, "stats": stats,
					"counts_meaning": extremeCountsMeaning,
				}
				if leadersTruncated {
					out["leaders_truncated"] = true
				}
				if membersTruncated {
					out["members_truncated"] = true
				}
				var notes []string
				// 來源彙整串（含更新時間），讓回答能標注資料時效與出處。
				// 以隊伍實際帶的 thread_id 為主：跨月／整年挑戰任務彙整串的
				// 分頁隊伍可能存到其他月份關卡（extreme_threads.stage_id 只是
				// 主標題對到的關卡），只比 stage_id 會漏列真正的來源串。
				if all, lerr := api.DB.ListExtremeThreads(); lerr == nil {
					byID := make(map[int64]db.ExtremeThread, len(all))
					for _, th := range all {
						byID[th.ThreadID] = th
					}
					seen := map[int64]bool{}
					var ids []int64
					for _, t := range teams {
						if t.ThreadID > 0 && !seen[t.ThreadID] {
							seen[t.ThreadID] = true
							ids = append(ids, t.ThreadID)
						}
					}
					for _, th := range all {
						if th.StageID == stage.ID && th.Status == "ok" && !seen[th.ThreadID] {
							seen[th.ThreadID] = true
							ids = append(ids, th.ThreadID)
						}
					}
					sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
					src := make([]map[string]any, 0, len(ids))
					for _, id := range ids {
						th, ok := byID[id]
						if !ok {
							continue
						}
						item := map[string]any{
							"thread_id":    th.ThreadID,
							"title":        th.Title,
							"fetched_at":   th.FetchedAt,
							"record_count": th.RecordCount,
							"status":       th.Status,
							"url":          fmt.Sprintf("https://forum.gamer.com.tw/C.php?bsn=23805&snA=%d", th.ThreadID),
						}
						if th.Error != "" {
							// fetched_at 會被失敗的嘗試推進；有 error 時 record_count
							// 與隊伍仍是舊資料，不能把更新時間當成最近一次成功。
							item["error"] = th.Error
						}
						src = append(src, item)
					}
					if len(src) > 0 {
						out["threads"] = src
					}
					// 極限通關新鮮度：彙整串回文（forum_replies，背景每 5 分鐘從巴哈補抓）常比
					// 試算表新（試算表由串主更新）。把「比最後入庫樓層新」的回文直接附在 threads
					// 上並加註，避免只憑舊表回答「沒有通關紀錄」。
					if fr, ferr := api.DB.ExtremeThreadFreshness(ids); ferr == nil {
						var stale []string
						for _, item := range src {
							id, _ := item["thread_id"].(int64)
							f, ok := fr[id]
							if !ok || f.NewReplyCount <= 0 {
								continue
							}
							item["last_team_floor"] = f.LastTeamFloor
							item["new_reply_count"] = f.NewReplyCount
							item["new_replies"] = f.NewReplies
							var latest string
							if n := len(f.NewReplies); n > 0 {
								b := f.NewReplies[n-1]
								latest = fmt.Sprintf("最新樓層 %d（%s，%s）「%s」", b.Floor, b.Author, b.PostedAt, b.Excerpt)
							}
							stale = append(stale, fmt.Sprintf("thread %d：已入庫隊伍最後樓層 %d，其後還有 %d 則回文（%s）",
								id, f.LastTeamFloor, f.NewReplyCount, latest))
						}
						if len(stale) > 0 {
							notes = append(notes, "彙整串回文比試算表新（試算表由串主更新、通常晚於回文）——"+strings.Join(stale, "；")+
								"。這些回文可能是尚未入表的投稿：回答「有沒有某卡通關紀錄／最新隊伍」前，先把 threads[].new_replies 與使用者問題比對（必要時 tos_forum_get thread=<thread_id> live=true 讀最新回文全文），不可只憑目前排行或 team_card=0 就說沒有；引用時標注回文樓層與時間。")
						}
					}
				}
				teamCard := int64(argInt(args, "team_card", 0))
				wantTeams, _ := args["teams"].(bool)
				if wantTeams || teamCard > 0 {
					details, truncated := extremeTeamDetails(api.DB, teams, teamCard, limit)
					out["teams"] = details
					out["teams_returned"] = len(details)
					if truncated {
						out["teams_truncated"] = true
					}
					switch {
					case len(teams) == 0:
						// 下方統一的 0 隊提示。
					case len(details) == 0 && teamCard > 0:
						notes = append(notes, fmt.Sprintf("卡片 %d 未出現在此關卡目前入庫的 %d 支投稿隊伍中（隊長／成員／戰友皆無）；試算表可能落後於彙整串回文——若 threads[].new_replies 有未入表回文，先 tos_forum_get thread=<thread_id> live=true 讀最新回文確認（或 tos_extreme_refresh thread=<thread_id> 重抓試算表），再決定是否能回答「沒有」，並向使用者說明資料時效。", teamCard, len(teams)))
					case truncated:
						notes = append(notes, fmt.Sprintf("隊伍明細僅列前 %d 筆（符合條件的隊伍超過 %d 筆；此關共 %d 隊入庫）；%s。",
							len(details), len(details), len(teams), extremeRaiseLimitHint(limit)))
					}
				}
				if len(teams) == 0 {
					base := "目前資料庫沒有此關卡的極限通關投稿。請勿只憑 0 隊就斷言沒有人通關：新開關卡可能尚未同步、或該關沒有彙整串；先 tos_forum_search 查此關「彙整」串回文，或用 tos_extreme_refresh thread=<彙整串編號或網址> 補抓後再查，並向使用者說明資料時效。"
					out["note"] = strings.TrimSpace(base + " " + strings.Join(notes, " "))
				} else {
					// leaders／members 排行榜受 limit 限制：沒上排行榜不代表沒出場，
					// 提醒呼叫端查特定卡要用 team_card（team_card 先篩選才套 limit）。
					if rankTruncated {
						notes = append(notes, fmt.Sprintf("leaders／members 排行只列前 %d 名（此關共 %d 隊入庫），未列在排行中不代表該卡沒出場；查特定卡片是否出現請帶 team_card=<卡片編號>（不受排行截斷影響）；%s。",
							limit, len(teams), extremeRaiseLimitHint(limit)))
					}
					if len(notes) > 0 {
						out["note"] = strings.Join(notes, " ")
					}
				}
				return out, nil
			},
		},
		{
			Name: "tos_extreme_refresh",
			Description: "即時抓取巴哈神魔板「通關隊長彙整」討論串與其 Google 試算表，更新本機資料庫。網路請求會節流；thread 模式（建議）數秒到數十秒，keyword 模式可能數分鐘。" +
				"呼叫會等到刷新完成才回傳；期間其他工具（ping、查詢等）仍可照常使用，client 取消請求（notifications/cancelled）會中止刷新。" +
				"同一時間只允許一個刷新，重疊呼叫會直接報錯。" +
				"指定 thread（編號或網址）只刷新該串，並回傳資料庫中的討論串列（stage_id／status／error／record_count）；否則依 keyword 搜尋並匯入最多 max_threads 串。" +
				"回傳 summary、updated（是否全部成功）與 note；部分失敗見 summary.errors（thread.error 標示試算表抓取失敗的串；匯入為冪等，可重跑）。" +
				"updated=true 且 thread.status=ok 時，用 tos_extreme_rank 帶 thread.stage_id（字串）即可查到新資料；no_sheet／no_stage 代表該串沒有可查的隊伍。",
			InputSchema: obj(map[string]any{
				"thread":      strProp("只刷新指定彙整串（巴哈討論串編號或網址）"),
				"keyword":     strProp("搜尋關鍵字（預設「通關隊長彙整」）"),
				"max_threads": intProp("本次最多匯入幾串（預設 20，上限 200）"),
				"max_pages":   intProp("搜尋結果最多翻幾頁（預設 10，上限 60）"),
			}),
			ContextHandler: func(ctx context.Context, args map[string]any) (any, error) {
				return mcpExtremeRefresh(ctx, api, args)
			},
		},
		{
			Name:     "tos_checkup_profile",
			ReadOnly: true,
			Description: "讀取已匯入本機的健檢中心背包快照：玩家暱稱、背包張數（copy_count）、卡片種類數（card_count）、滿等張數與卡片清單（含等級／技能／昇華）。" +
				"支援依屬性／種族／星數／標籤（含隊伍技）／關鍵字篩選，避免 6★ 核心隊員被高星清單截斷。" +
				"需先由使用者在終端機執行 tos-tool checkup login 與 tos-tool checkup import（驗證碼只在使用者手上）。",
			InputSchema: obj(map[string]any{
				"uid":      intProp("玩家 UID（預設登入帳號）"),
				"attr":     strProp("過濾屬性：水/火/木/光/暗"),
				"race":     strProp("過濾種族：人類/神族/魔族/獸類/龍類/妖精類/機械族"),
				"min_star": intProp("最低星數"),
				"max_star": intProp("最高星數"),
				"tag":      strProp("依功能標籤或隊伍技關鍵字篩選（如 無視拼圖盾、強化突破）"),
				"query":    strProp("依卡名、系列或卡號關鍵字篩選"),
				"only_max": boolProp("只列滿等卡（level_max=true）"),
				"limit":    intProp("顯示卡片數（預設 30，最大 200）"),
			}),
			Handler: func(args map[string]any) (any, error) {
				return mcpCheckupProfile(api, int64(argInt(args, "uid", 0)), args)
			},
		},
		{
			Name:     "tos_checkup_rank",
			ReadOnly: true,
			Description: "個人化極限通關排行：把玩家背包與指定關卡的彙整隊伍比對，自動納入進化鏈／造型等效卡（matched_id／match_kind=\"equiv\"），" +
				"回傳可組出的隊長／隊伍，以及缺卡隊伍與背包中同功能標籤的替代候選（substitutes；依同系列優先排序，same_series=true 表示與缺卡同系列）。戰友不計入需求（可借用）。需先匯入背包。",
			InputSchema: obj(map[string]any{
				"stage": strProp("關卡名稱或編號"),
				"uid":   intProp("玩家 UID（預設登入帳號）"),
				"top":   intProp("每位隊長保留的隊伍數（預設 2）"),
			}, "stage"),
			Handler: func(args map[string]any) (any, error) {
				stageArg := argIdent(args, "stage")
				if stageArg == "" {
					return nil, fmt.Errorf("缺少 stage 參數")
				}
				return mcpCheckupRank(api, stageArg, int64(argInt(args, "uid", 0)), argInt(args, "top", 2))
			},
		},
		{
			Name:     "tos_checkup_popular",
			ReadOnly: true,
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
			Name:     "tos_db_stats",
			ReadOnly: true,
			Description: "資料庫概況：卡片/技能/關卡/標籤數量、各類技能分佈、最近爬取時間（資料新鮮度）。" +
				"在回答前確認資料是否足以支撐問題時使用。",
			InputSchema: obj(map[string]any{}),
			Handler: func(args map[string]any) (any, error) {
				return api.Stats()
			},
		},
	}
	return append(append(append(append(append(append(tools, forumMCPTools(api)...), teamSkillMCPTools(api)...), agentNoteMCPTools(api)...), levelCalcMCPTools(api)...), officialNewsMCPTools(api)...), refreshMCPTools(api)...)
}

// ───────────────────────── 極限通關即時刷新 ─────────────────────────

// newExtremeClient 可被測試替換，指向假的巴哈／試算表站台。
var newExtremeClient = extreme.NewClient

// renderImageSem 限制同時進行的圖卡生成（抓圖＋寫檔＋點陣化都很吃資源）。
// 伺服器上同時來兩三個 render 會讓抓圖佇列與記憶體一起爆掉。
var renderImageSem = make(chan struct{}, 1)

// argThread 讀取 thread 參數：接受字串（編號或網址）或 JSON 數字。
// 有給但無效（非字串或數字、"0"、負數）一律報錯，避免靜默改跑 keyword 全量匯入。
func argThread(args map[string]any) (int64, error) {
	v, ok := args["thread"]
	if !ok || v == nil {
		return 0, nil
	}
	var s string
	switch t := v.(type) {
	case string:
		s = strings.TrimSpace(t)
	case float64:
		s = strconv.FormatInt(int64(t), 10)
	case int:
		s = strconv.Itoa(t)
	default:
		return 0, fmt.Errorf("thread 需為討論串編號或網址")
	}
	if s == "" {
		return 0, nil
	}
	return extreme.ParseThreadID(s)
}

// extremeRefreshMu 確保同時只有一個刷新在寫資料庫（刷新會開可寫連線抓網路，
// 兩個並行刷新只是重複抓取並拉長彼此時間）。
var extremeRefreshMu sync.Mutex

// mcpExtremeRefresh 即時抓取彙整串與試算表並寫入資料庫。
// MCP server 的連線是 query_only，這裡用同一路徑另開可寫連線。
// ctx 由 MCP server 提供：client 取消（notifications/cancelled）或連線結束時中止。
func mcpExtremeRefresh(ctx context.Context, api *toolapi.API, args map[string]any) (any, error) {
	threadID, err := argThread(args)
	if err != nil {
		return nil, err
	}
	if !extremeRefreshMu.TryLock() {
		return nil, fmt.Errorf("已有另一個 tos_extreme_refresh 正在執行，請等它結束再試")
	}
	defer extremeRefreshMu.Unlock()
	// 與 cron／CLI（refresh.Run*）共用同一把資料庫層防重入鎖：背景刷新
	// 正在匯入時不要再開第二個可寫連線一起抓網路、互搶交易。
	releaseLock, lerr := refresh.AcquireLock(api.DB.Path() + ".refresh.lock")
	if lerr != nil {
		if strings.Contains(lerr.Error(), "已在執行中") || strings.Contains(lerr.Error(), "鎖檔競爭") {
			return nil, fmt.Errorf("已有背景刷新（排程）或其他重新整理正在執行，請稍後再試")
		}
		return nil, fmt.Errorf("無法取得刷新鎖：%w", lerr)
	}
	defer releaseLock()
	maxThreads := argInt(args, "max_threads", 20)
	if maxThreads <= 0 {
		maxThreads = 20
	}
	if maxThreads > 200 {
		maxThreads = 200
	}
	maxPages := argInt(args, "max_pages", 10)
	if maxPages <= 0 {
		maxPages = 10
	}
	if maxPages > 60 {
		maxPages = 60
	}
	keyword := strings.TrimSpace(argStr(args, "keyword"))
	if keyword == "" {
		keyword = "通關隊長彙整"
	}

	d, err := db.Open(api.DB.Path())
	if err != nil {
		return nil, fmt.Errorf("開啟資料庫（可寫）: %w", err)
	}
	defer d.Close()

	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	im := &extreme.Importer{DB: d, Client: newExtremeClient()}
	var summary *extreme.ImportSummary
	if threadID > 0 {
		summary, err = im.ImportOne(ctx, threadID)
	} else {
		summary, err = im.Import(ctx, extreme.ImportOptions{
			Keyword: keyword, MaxPages: maxPages, MaxThreads: maxThreads,
		})
	}
	if err != nil {
		// 部分資料可能已提交（逐串／逐分頁），把已寫入的範圍一併告訴呼叫端。
		// Import 在搜尋階段就失敗時 summary 為 nil。
		if summary != nil {
			return nil, fmt.Errorf("%w（本次已寫入：討論串 %d、試算表 %d、分頁 %d、隊伍 %d；匯入為冪等，可安全重跑）",
				err, summary.Threads, summary.Sheets, summary.Tabs, summary.Teams)
		}
		return nil, err
	}
	updated := len(summary.Errors) == 0 && summary.Threads > 0
	out := map[string]any{
		"summary": summary,
		"updated": updated,
	}
	// thread 模式先讀回資料庫中的討論串列（stage_id／status／error），
	// note 再依實際狀態給下一步，避免對 no_sheet／no_stage 的串叫 rank 查詢。
	var threadPtr *db.ExtremeThread
	if threadID > 0 {
		if threads, lerr := d.ListExtremeThreads(); lerr == nil {
			for i := range threads {
				if threads[i].ThreadID == threadID {
					th := threads[i]
					threadPtr = &th
					break
				}
			}
		}
	}
	if threadPtr != nil {
		out["thread"] = *threadPtr
		out["thread_updated"] = summary.Threads > 0
	}
	switch {
	case len(summary.Errors) > 0:
		out["note"] = "部分資料未更新（見 summary.errors；thread.error 標示試算表抓取失敗的串，其 record_count 為舊值）。" +
			"已寫入的資料仍可用 tos_extreme_rank 查詢；匯入為冪等，可重跑。"
	case threadID > 0 && summary.Threads == 0 && threadPtr == nil:
		out["note"] = "未更新指定的討論串（抓取失敗或該串不存在），資料庫也沒有這串的資料；修正後可重試。"
	case threadID > 0 && summary.Threads == 0:
		out["note"] = "未更新指定的討論串；回傳的 thread 是資料庫中的舊資料（fetched_at 為最近一次嘗試時間，thread.error 說明失敗原因；record_count 維持舊值）。"
	case threadID > 0 && threadPtr != nil && threadPtr.Status == "ok" && threadPtr.StageID > 0:
		out["note"] = fmt.Sprintf("已更新本機資料庫。下一步：tos_extreme_rank stage=%q（即回傳的 thread.stage_id，以字串傳）。",
			strconv.FormatInt(threadPtr.StageID, 10))
	case threadID > 0 && threadPtr != nil:
		out["note"] = fmt.Sprintf("已更新本機資料庫，但該串目前沒有可查的排行（thread.status=%s）。"+
			"no_sheet 表示該串沒有試算表；no_stage 表示標題中的關卡尚未對位（需先更新關卡資料），"+
			"tos_extreme_rank 查不到這串的隊伍。", threadPtr.Status)
	case summary.Threads == 0:
		out["note"] = "本次搜尋沒有匯入任何討論串（可調整 keyword／max_pages 後重試）。"
	default:
		out["note"] = "已更新本機資料庫；用 tos_extreme_rank 依關卡名稱或 stage_id 查詢（同名挑戰任務按月各一筆，指定 stage_id 最準）。"
	}
	return out, nil
}

// ───────────────────────── 極限通關：隊伍明細與非管理員刷新 ─────────────────────────

// extremeRankLimitCap 是 tos_extreme_rank limit 參數的上限。
const extremeRankLimitCap = 200

// extremeLimitHint 回傳 card 模式截斷時對 limit 的建議片段（已達上限時不叫呼叫端調高）。
func extremeLimitHint(limit int) string {
	if limit >= extremeRankLimitCap {
		return fmt.Sprintf("已達 limit 上限 %d，", extremeRankLimitCap)
	}
	return fmt.Sprintf("可帶 limit（上限 %d）或", extremeRankLimitCap)
}

// extremeRaiseLimitHint 回傳排行／明細截斷時對 limit 的建議片段。
func extremeRaiseLimitHint(limit int) string {
	if limit >= extremeRankLimitCap {
		return fmt.Sprintf("已達 limit 上限 %d", extremeRankLimitCap)
	}
	return fmt.Sprintf("可調高 limit（上限 %d）或縮小範圍", extremeRankLimitCap)
}

// extremeTeamHasCard 回報隊伍是否含指定卡片編號（隊長、成員或戰友）。
func extremeTeamHasCard(t db.ExtremeTeam, cardID int64) bool {
	if t.LeaderCardID == cardID || t.HelperCardID == cardID {
		return true
	}
	for _, id := range t.MemberIDs {
		if id == cardID {
			return true
		}
	}
	return false
}

// extremeTeamDetails 把指定關卡的投稿隊伍轉成工具輸出：floor_author 已由
// ExtremeTeamsForStage join forum_replies 帶出；teamCard>0 只留含該卡的隊伍，
// 最多 limit 筆（上限 200），並以 cards 帶出隊長／成員／戰友卡名。
// 回傳 (明細, 是否因 limit 截斷)。
func extremeTeamDetails(d *db.DB, teams []db.ExtremeTeam, teamCard int64, limit int) ([]map[string]any, bool) {
	if limit <= 0 {
		limit = 20
	}
	if limit > 200 {
		limit = 200
	}
	filtered := make([]db.ExtremeTeam, 0, len(teams))
	truncated := false
	for _, t := range teams {
		if teamCard > 0 && !extremeTeamHasCard(t, teamCard) {
			continue
		}
		if len(filtered) >= limit {
			truncated = true
			break
		}
		filtered = append(filtered, t)
	}
	ids := make([]int64, 0, len(filtered)*4)
	seen := map[int64]bool{}
	addID := func(id int64) {
		if id > 0 && !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	for _, t := range filtered {
		addID(t.LeaderCardID)
		addID(t.HelperCardID)
		for _, m := range t.MemberIDs {
			addID(m)
		}
	}
	names, _ := d.CardNamesByIDs(ids)
	out := make([]map[string]any, 0, len(filtered))
	for _, t := range filtered {
		m := map[string]any{
			"floor":          t.Floor,
			"thread_id":      t.ThreadID,
			"leader_card_id": t.LeaderCardID,
			"leader_name":    names[t.LeaderCardID],
		}
		if t.FloorAuthor != "" {
			m["floor_author"] = t.FloorAuthor
		}
		if len(t.MemberIDs) > 0 {
			m["member_ids"] = t.MemberIDs
			mn := make([]string, len(t.MemberIDs))
			for i, id := range t.MemberIDs {
				mn[i] = names[id]
			}
			m["member_names"] = mn
		}
		if t.HelperCardID > 0 {
			m["helper_card_id"] = t.HelperCardID
			m["helper_name"] = names[t.HelperCardID]
		}
		if t.CardCount > 0 {
			m["card_count"] = t.CardCount
		}
		if t.TimeCards > 0 {
			m["time_cards"] = t.TimeCards
		}
		if t.TeamType != "" {
			m["team_type"] = t.TeamType
		}
		if t.GroupLabel != "" {
			m["group_label"] = t.GroupLabel
		}
		if t.RecordType != "" {
			m["record_type"] = t.RecordType
		}
		if t.Note != "" {
			m["note"] = t.Note
		}
		if t.TabName != "" {
			m["tab_name"] = t.TabName
		}
		if t.Section != "" {
			m["section"] = t.Section
		}
		out = append(out, m)
	}
	return out, truncated
}

// extremeUserRefreshCooldown 是非管理員再次觸發同一彙整串抓取的最小間隔。
// 背景 cron 每 5 分鐘就同步一次，使用者的即時刷新只是補最後一小段空窗。
const extremeUserRefreshCooldown = 5 * time.Minute

// extremeUserRefreshMinInterval 是非管理員觸發「實際抓取」的全域最小間隔：
// 每人每串的冷卻之外再限制整體觸發頻率，避免輪流指定不同彙整串連續重抓
// 試算表（主機資源與上游請求都有限）。
const extremeUserRefreshMinInterval = 30 * time.Second

var (
	extremeUserRefreshMu   sync.Mutex
	extremeUserRefreshLast time.Time
)

// extremeUserRefreshThrottle 檢查並記錄非管理員刷新觸發時間（全域節流）。
func extremeUserRefreshThrottle(now time.Time) error {
	extremeUserRefreshMu.Lock()
	defer extremeUserRefreshMu.Unlock()
	if !extremeUserRefreshLast.IsZero() {
		if wait := extremeUserRefreshMinInterval - now.Sub(extremeUserRefreshLast); wait > 0 {
			return fmt.Errorf("剛剛已有人觸發即時刷新，請 %d 秒後再試（背景每 5 分鐘會自動同步）", int(wait.Seconds())+1)
		}
	}
	extremeUserRefreshLast = now
	return nil
}

// extremeSeriesThreadKnown 回報討論串編號是否為已收錄的「通關隊長彙整」系列串
// （extreme_threads 或 forum_threads 任一有符合的標題即可）。非管理員的即時
// 刷新只接受已知的系列串：任意討論串（例如使用者自貼、第一樓連到自製試算表的
// 串）不能透過這個入口觸發匯入。
func extremeSeriesThreadKnown(d *db.DB, threadID int64) (bool, error) {
	threads, err := d.ListExtremeThreads()
	if err != nil {
		return false, err
	}
	for _, th := range threads {
		if th.ThreadID == threadID && db.IsExtremeSeriesTitle(th.Title) {
			return true, nil
		}
	}
	title, ok, err := d.ForumThreadTitle(threadID)
	if err != nil {
		return false, err
	}
	return ok && db.IsExtremeSeriesTitle(title), nil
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

func mcpCheckupProfile(api *toolapi.API, uid int64, args map[string]any) (any, error) {
	uid, err := mcpCheckupUID(uid)
	if err != nil {
		return nil, err
	}
	return queryCheckupProfile(api, uid, args, "找不到 UID %d 的背包快照（先執行 tos-tool checkup import）")
}

func mcpCheckupRank(api *toolapi.API, stageArg string, uid int64, top int) (any, error) {
	uid, err := mcpCheckupUID(uid)
	if err != nil {
		return nil, err
	}
	return queryCheckupRank(api, stageArg, uid, top, "找不到 UID %d 的背包快照（先執行 tos-tool checkup import）")
}

func queryCheckupProfile(api *toolapi.API, uid int64, args map[string]any, emptyErrFmt string) (any, error) {
	prof, err := api.DB.CheckupProfile(uid)
	if err != nil {
		return nil, fmt.Errorf(emptyErrFmt, uid)
	}
	limit := argInt(args, "limit", 30)
	if limit <= 0 {
		limit = 30
	}
	if limit > 200 {
		limit = 200
	}
	onlyMax, _ := args["only_max"].(bool)
	opt := db.CheckupFilterOptions{
		Attr:    argStr(args, "attr"),
		Race:    argStr(args, "race"),
		MinStar: argInt(args, "min_star", 0),
		MaxStar: argInt(args, "max_star", 0),
		Tag:     argStr(args, "tag"),
		Query:   argStr(args, "query"),
		OnlyMax: onlyMax,
		Limit:   limit,
	}
	hasFilter := opt.Attr != "" || opt.Race != "" || opt.MinStar > 0 || opt.MaxStar > 0 || opt.Tag != "" || opt.Query != "" || opt.OnlyMax
	if hasFilter {
		filtered, matchedCount, levelMax, ferr := api.DB.CheckupCardsFiltered(uid, opt)
		if ferr != nil {
			return nil, ferr
		}
		if filtered == nil {
			filtered = []db.CheckupCard{}
		}
		return map[string]any{
			"player": prof.Player, "card_count": len(prof.Cards), "copy_count": prof.Copies,
			"level_max": levelMax, "matched_count": matchedCount,
			"shown": len(filtered), "cards": filtered,
		}, nil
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
		"player": prof.Player, "card_count": len(prof.Cards), "copy_count": prof.Copies, "level_max": levelMax,
		"shown": n, "cards": cards[:n],
	}, nil
}

func tacticalTagsOnly(tags []string) []string {
	var out []string
	for _, t := range tags {
		switch t {
		case "attack-up", "hp-up", "recovery-up", "damage-up", "combo-damage-up":
			continue
		}
		out = append(out, t)
	}
	return out
}

func queryCheckupRank(api *toolapi.API, stageArg string, uid int64, top int, emptyErrFmt string) (any, error) {
	prof, err := api.DB.CheckupProfile(uid)
	if err != nil {
		return nil, fmt.Errorf(emptyErrFmt, uid)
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

	reqIDSet := map[int64]bool{}
	var reqIDs []int64
	addReq := func(id int64) {
		if id > 0 && id < 90000 && !reqIDSet[id] {
			reqIDSet[id] = true
			reqIDs = append(reqIDs, id)
		}
	}
	helperSet := map[int64]bool{}
	var helperIDs []int64
	for _, t := range teams {
		addReq(t.LeaderCardID)
		if t.HelperCardID > 0 && t.HelperCardID < 90000 && !helperSet[t.HelperCardID] {
			helperSet[t.HelperCardID] = true
			helperIDs = append(helperIDs, t.HelperCardID)
		}
		for _, mid := range t.MemberIDs {
			addReq(mid)
		}
	}
	equivMap, _ := api.DB.EquivalentCardMap(reqIDs)
	reqTagMap, _ := api.DB.CardTacticalTagsByIDs(reqIDs)
	missingTags := make(map[int64][]string, len(reqTagMap))
	for id, ts := range reqTagMap {
		if tt := tacticalTagsOnly(ts); len(tt) > 0 {
			missingTags[id] = tt
		}
	}
	ownedIDs := make([]int64, 0, len(prof.Cards))
	cardStars := make(map[int64]int, len(prof.Cards)+len(reqIDs))
	cardNames := make(map[int64]string, len(prof.Cards)+len(reqIDs))
	for _, c := range prof.Cards {
		ownedIDs = append(ownedIDs, c.CardID)
		if c.Star > 0 {
			cardStars[c.CardID] = c.Star
		}
		if c.Name != "" {
			cardNames[c.CardID] = c.Name
		}
	}
	boxRawTags, _ := api.DB.CardTacticalTagsByIDs(ownedIDs)
	boxTags := make(map[int64][]string, len(boxRawTags))
	for id, ts := range boxRawTags {
		if tt := tacticalTagsOnly(ts); len(tt) > 0 {
			boxTags[id] = tt
		}
	}

	var metaIDs []int64
	metaIDs = append(metaIDs, reqIDs...)
	metaIDs = append(metaIDs, helperIDs...)
	metaIDs = append(metaIDs, ownedIDs...)
	for _, eqs := range equivMap {
		metaIDs = append(metaIDs, eqs...)
	}
	cardMeta := make(map[int64]checkup.CardMeta, len(metaIDs))
	if metas, err := api.DB.CardsMetaByIDs(metaIDs); err == nil {
		for id, m := range metas {
			if m.Name != "" {
				cardNames[id] = m.Name
			}
			if m.Star > cardStars[id] {
				cardStars[id] = m.Star
			}
			cardMeta[id] = checkup.CardMeta{
				ID: id, Name: m.Name, Attr: m.Attr, Race: m.Race, Series: m.Series, Star: m.Star,
			}
		}
	}
	teamSkillRules := make(map[int64][]checkup.TeamSkillRule)
	if tssByCard, err := api.DB.TeamSkillsForCards(metaIDs); err == nil {
		for id, rows := range tssByCard {
			for _, ts := range rows {
				if strings.TrimSpace(ts.Activate) == "" {
					continue
				}
				name := ts.CardName
				if name == "" {
					name = cardNames[id]
				}
				teamSkillRules[id] = append(teamSkillRules[id], checkup.TeamSkillRule{
					OwnerCardID:   id,
					OwnerCardName: name,
					Activate:      ts.Activate,
					Description:   ts.Description,
				})
			}
		}
	}

	opts := checkup.RankOptions{
		EquivIDs:        equivMap,
		MissingCardTags: missingTags,
		BoxCardTags:     boxTags,
		CardNames:       cardNames,
		CardStars:       cardStars,
		MaxSubstitutes:  3,
		CardMeta:        cardMeta,
		TeamSkillRules:  teamSkillRules,
	}
	buildable, lacking := checkup.RankStageWithOptions(teams, owned, top, opts)

	var ids []int64
	for _, g := range append(append([]checkup.LeaderCoverage{}, buildable...), lacking...) {
		ids = append(ids, g.LeaderCardID)
		for _, t := range g.Teams {
			if t.HelperCardID > 0 {
				ids = append(ids, t.HelperCardID)
			}
			for _, r := range t.Required {
				ids = append(ids, r.CardID)
				if r.MatchedID > 0 {
					ids = append(ids, r.MatchedID)
				}
				for _, sub := range r.Substitutes {
					ids = append(ids, sub.CardID)
				}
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
