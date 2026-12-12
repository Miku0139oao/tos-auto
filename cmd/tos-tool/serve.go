// serve 子命令：tos-ai.app 的常駐 MCP 服務。
// 部署鏈：Cloudflare（橘雲）→ HAProxy（SNI 分流）→ Caddy（TLS、注入 XFF）→ 本服務（僅綁 loopback）。
package main

import (
	"context"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/Miku0139oao/tos-auto/internal/auth"
	"github.com/Miku0139oao/tos-auto/internal/db"
	"github.com/Miku0139oao/tos-auto/internal/httpapi"
	"github.com/Miku0139oao/tos-auto/internal/mcp"
	"github.com/Miku0139oao/tos-auto/internal/toolapi"
	"github.com/Miku0139oao/tos-auto/internal/version"
)

func cmdServe(args []string) error {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	addr := fs.String("addr", "127.0.0.1:18080", "監聽位址（僅綁 loopback，由 Caddy 反代）")
	dbPath := fs.String("db", "", "SQLite 資料庫路徑（預設 TOS_DB 或 /var/lib/tos-ai/tos.db）")
	baseURL := fs.String("base-url", "https://tos-ai.app", "對外服務網址")
	if err := fs.Parse(args); err != nil {
		return err
	}
	path := *dbPath
	if path == "" {
		path = os.Getenv("TOS_DB")
	}
	if path == "" {
		path = "/var/lib/tos-ai/tos.db"
	}
	stateKey, err := envKey("TOS_STATE_KEY")
	if err != nil {
		return err
	}
	ipKey, err := envKey("TOS_IP_HASH_KEY")
	if err != nil {
		return err
	}

	d, err := db.Open(path)
	if err != nil {
		return err
	}
	defer d.Close()
	// 啟動守衛：未 bootstrap、無 active 管理員、或被新版 binary 汙染過的種子，一律拒絕啟動。
	if err := d.CheckServeReadiness(); err != nil {
		return fmt.Errorf("拒絕啟動：%w", err)
	}

	am := auth.New(d)
	baseAPI := toolapi.New(d)
	baseAPI.Portrait = toolapi.WikiPortrait()

	cfg := httpapi.Config{
		BaseURL:             *baseURL,
		DiscordClientID:     os.Getenv("TOS_DISCORD_CLIENT_ID"),
		DiscordClientSecret: os.Getenv("TOS_DISCORD_CLIENT_SECRET"),
		DiscordRedirectURL:  os.Getenv("TOS_DISCORD_REDIRECT_URI"),
		DiscordGuildID:      os.Getenv("TOS_DISCORD_GUILD_ID"),
		StateKey:            stateKey,
		IPHashKey:           ipKey,
		MCPName:             "tos-copilot",
		MCPVersion:          version.Version,
		MCPInstructions:     serveMCPInstructions,
		InviteOnly:          parseEnvBool(os.Getenv("TOS_INVITE_ONLY")),
		CookieDomain:        os.Getenv("TOS_COOKIE_DOMAIN"),
		// 選填的配額／限流覆寫（0＝用預設值；chat 後端等共用來源部署時可調高 IP 桶）。
		UserRPS:      envFloat("TOS_MCP_USER_RPS"),
		UserBurst:    envFloat("TOS_MCP_USER_BURST"),
		UserDaily:    envInt("TOS_MCP_USER_DAILY"),
		IPRPS:        envFloat("TOS_MCP_IP_RPS"),
		IPBurst:      envFloat("TOS_MCP_IP_BURST"),
		IPDaily:      envInt("TOS_MCP_IP_DAILY"),
		UnauthPerMin: envFloat("TOS_MCP_UNAUTH_PER_MIN"),
		// 受信任的服務來源 IP（逗號分隔），例如遠端 chat 後端；不計 per-IP 桶。
		TrustedIPs: splitCSV(os.Getenv("TOS_TRUSTED_IPS")),
	}
	// serve 模式的工具集：per-request API；依名稱套用可見性旗標（B 的 tools 檔維持不動）。
	srv := httpapi.New(cfg, d, am, baseAPI, serveToolsFor, func(format string, a ...any) {
		fmt.Fprintf(os.Stderr, format+"\n", a...)
	})
	defer srv.Close()

	// 每日修剪：user_logs 與用量統計保留 30 天（設計規範 §9）。啟動先跑一次，之後每 24h。
	pruneDone := make(chan struct{})
	defer close(pruneDone)
	prune := func() {
		cutoff := time.Now().AddDate(0, 0, -30).Format("2006-01-02")
		if err := d.PruneUsageBefore(cutoff); err != nil {
			fmt.Fprintf(os.Stderr, "修剪用量與使用者日誌失敗：%v\n", err)
		}
	}
	prune()
	go func() {
		t := time.NewTicker(24 * time.Hour)
		defer t.Stop()
		for {
			select {
			case <-t.C:
				prune()
			case <-pruneDone:
				return
			}
		}
	}()

	hs := &http.Server{
		Addr:              *addr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	errCh := make(chan error, 1)
	go func() { errCh <- hs.ListenAndServe() }()
	fmt.Fprintf(os.Stderr, "tos-ai serve 監聽 %s（db=%s）\n", *addr, path)

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	select {
	case s := <-sig:
		fmt.Fprintf(os.Stderr, "收到 %v，關閉中…\n", s)
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = hs.Shutdown(ctx)
		return nil
	case err := <-errCh:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	}
}

// envKey 讀取 32 bytes hex（64 字元）金鑰；未設定或格式不符即拒絕啟動。
func envKey(name string) ([]byte, error) {
	v := strings.TrimSpace(os.Getenv(name))
	if v == "" {
		return nil, fmt.Errorf("必須設定環境變數 %s（32 bytes hex，可用 openssl rand -hex 32 產生）", name)
	}
	b, err := hex.DecodeString(v)
	if err != nil || len(b) != 32 {
		return nil, fmt.Errorf("環境變數 %s 必須是 64 個 hex 字元（32 bytes）", name)
	}
	return b, nil
}

// parseEnvBool 解析環境變數的布林值（1/true/yes/on 視為真）。
func parseEnvBool(s string) bool {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

// envFloat 讀取選填的正數環境變數；未設定或格式錯誤回 0，由 Config.applyDefaults 補預設。
func envFloat(name string) float64 {
	v, err := strconv.ParseFloat(strings.TrimSpace(os.Getenv(name)), 64)
	if err != nil || v <= 0 {
		return 0
	}
	return v
}

// envInt 讀取選填的正整數環境變數；未設定或格式錯誤回 0，由 Config.applyDefaults 補預設。
func envInt(name string) int64 {
	v, err := strconv.ParseInt(strings.TrimSpace(os.Getenv(name)), 10, 64)
	if err != nil || v <= 0 {
		return 0
	}
	return v
}

// splitCSV 將逗號分隔的環境變數拆成去空白、去掉空項的清單。
func splitCSV(s string) []string {
	var out []string
	for _, part := range strings.Split(s, ",") {
		if part = strings.TrimSpace(part); part != "" {
			out = append(out, part)
		}
	}
	return out
}

// serveToolsFor 依請求身分套用 serve 模式權限旗標與逾時，並過濾可見工具集。
func serveToolsFor(api *toolapi.API, admin bool) []mcp.Tool {
	tools := append(mcpTools(api), noteAdminMCPTools(api)...)
	for i := range tools {
		switch tools[i].Name {
		case "tos_checkup_profile", "tos_checkup_rank":
			// hosted：需在帳號中心綁定健檢；工具永遠可見，未綁定時回引導訊息。
			name := tools[i].Name
			if name == "tos_checkup_profile" {
				tools[i].Description = "讀取你在健檢中心綁定的背包快照（暱稱、背包張數 copy_count、卡片種類數 card_count、滿等張數與卡片清單；支援 attr／race／tag／min_star／query 過濾避免 6★ 核心卡被截斷）。需先在 https://tos-ai.app/account/checkup 以 UID 與活動驗證碼綁定。"
			} else {
				tools[i].Description = "個人化極限通關排行：把你的背包與指定關卡的彙整隊伍比對，自動納入進化／造型等效卡與缺卡同標籤替代推薦（substitutes）。需先在 https://tos-ai.app/account/checkup 綁定健檢中心。"
			}
			tools[i].Handler = func(args map[string]any) (any, error) {
				uid, ok := api.DB.CheckupBindingUID(api.UserID())
				if !ok {
					return map[string]any{
						"bound":   false,
						"message": "尚未綁定健檢中心。請到 https://tos-ai.app/account/checkup 以遊戲 UID 與活動驗證碼綁定後再試。",
					}, nil
				}
				if name == "tos_checkup_profile" {
					return hostedCheckupProfile(api, uid, args)
				}
				stageArg := strings.TrimSpace(argStr(args, "stage"))
				if stageArg == "" {
					return nil, fmt.Errorf("缺少 stage 參數")
				}
				return hostedCheckupRank(api, stageArg, uid, argInt(args, "top", 2))
			}
		case "tos_checkup_popular":
			// 全體統計免綁定，維持開放。
			tools[i].Description = "健檢中心全體玩家統計（免綁定）：常用隊長、某隊長的常見隊員、建議關卡與隊伍。count 欄位是名次（1＝最常用），不是使用次數。"
		case "tos_extreme_refresh", "tos_forum_refresh", "tos_db_stats":
			tools[i].AdminOnly = true
		case "tos_remember":
			if !admin {
				orig := tools[i].Handler
				tools[i].Handler = func(args map[string]any) (any, error) {
					if argBool(args, "shared") {
						return nil, fmt.Errorf("shared=true 僅管理員可用；一般使用者的筆記一律保存在個人私有空間")
					}
					return orig(args)
				}
			}
		}
		// 批次抓取（多頁列表、彙整串全頁回文）常超過 90 秒；與 handler 內部的
		// 10 分鐘上限對齊，避免 transport 在批次中途取消（HTTP 層另留餘裕）。
		timeout := 90 * time.Second
		switch tools[i].Name {
		case "tos_extreme_refresh", "tos_forum_refresh":
			timeout = 10 * time.Minute
		}
		tools[i].Timeout = timeout
	}
	return mcp.FilterVisible(tools, admin)
}

// serveMCPInstructions 是遠端多租戶服務隨 initialize 回覆給 client 的系統提示（design-spec §6、integration-spec §5）。
const serveMCPInstructions = `神魔之塔攻略資料庫（tos-ai.app 遠端多租戶服務；資料來自繁體中文維基、巴哈姆特神魔板與 tos-tools 社群資料，定期自動更新）。
使用建議：
1. 先 tos_get_stage / tos_search 確認關卡與敵技正確名稱；tos_get_stage 已附帶整關摘要 briefing（所需解盾標籤、建議時光牌、雙血／隨機／起結有序警告）與 scene_skills 場景技。
2. 以 tos_counters 查詢敵技破解：結果同時包含主動／隊長解盾卡（counter_cards）、**隊伍技解盾與發動條件（team_skill_counters）**、**時光牌對策（time_card_counters／time_cards）**與**龍刻／武裝對策（dragonware_counters／dragonware）**；支援「始終盾 / 紅綠燈」「禁消」「加護珠」「聖果」「兩相消耗 / 機制殺」「%盾」等玩家統稱。
3. 以 tos_find_cards_by_tag / tos_search 找可用卡、時光牌（kind=chronon）或龍刻武裝（kind=dragonware）；tos_get_card 會附帶 variants（同角色高星變體提醒）、synergy（進化／變身／合體／切換形態 switch_forms／造型／推薦龍刻）、transformed_skills、已解析 dragonware 詳情與適配 time_cards。
4. 神魔戰術校準與攻略推理：組隊預設**允許隊員重複同編號卡片（複製人）**，僅關卡 limit_text／場景或隊長／隊伍技明寫「不可重複」時禁止；戰友主動技一律可開。組隊或分析攻略必先完成（條件盤點（含主動技多選一與條件式分支、如 #11330 刻刻帝十二之彈全約戰＋隊中狂三含施放者本身共 3 張即 10%＋30%×3＝100% 總血消耗，僅刻印減耗採自身除外，標明已滿足／可滿足／不可滿足）→ 逐波策略枚舉可用對策與代價（隊伍技／主動／龍刻／時光牌／手轉）→ 比較取捨），斷言做不到前須複檢是否漏掉複製人、條件式效果或替代方案，結論附依據、未確認處標「待確認」並可直接問使用者。絕不捏造卡名／技名；「破防」不等於無視強化／拼圖／連擊／形狀盾；**兩相消耗／機制殺（傳統減傷／意志無效，須「敵技減傷至 0」或「無視兩相消耗」，如 #11307/#11308）不可與反饋傷害混淆**；加護符石盾須以製造／掉落加護珠技能補充並避開引爆加護珠；時光牌全隊限 1 張（最高 3★、L5 與 FP 消耗為準）；無縫循環必核對 CD／EP 與跳技來源；雙血／三血與隨機波次不可誤判為同時多敵；起結有序（紅綠燈）需依序轉停或開無視起結有序／時光牌。
5. 攻略圖卡與健檢：需要圖卡用 tos_render_image；tos_checkup_profile／tos_checkup_rank 需先於 https://tos-ai.app/account/checkup 綁定（僅查自己背包）——高星卡過多時請帶 attr／race／tag／query 過濾 profile 以防 6★ 核卡被截斷，rank 已自動支援進化／切換形態／造型等效、含變身與隊伍技標籤的替代建議（substitutes）及隊伍技條件告警（activation_warnings）；tos_checkup_popular 免綁定（count 是名次不是次數）。
6. 需要「實際通關隊伍」時用 tos_extreme_rank（巴哈彙整串＋試算表投稿）。同名挑戰任務每月各一筆，直接用 stage_id 最準。
7. 社群知識（巴哈神魔板）：玩家黑話用語先查 tos_terms；轉珠／組隊技巧、版本玩法、活動攻略用 tos_forum_search 檢索、tos_forum_get 讀第一樓全文與已收錄回文（reply_posts）。查「某卡／某隊長能不能過某關」時先找該關的「通關隊長彙整」串（標題含「彙整」）：通關紀錄在回文裡、以卡片編號記載（如「11201/54/1 排行」），搜尋會自動把角色名展開為卡片編號（expanded_card_ids）；reply_posts 為空時請管理員以 tos_forum_refresh thread=<編號> 補抓。社群內容新舊混雜，機制與數值以 tos_get_stage／tos_counters 為準並標注時效。
8. 隊伍技（team_skills）：組隊或解盾前先 tos_team_skill card=<隊長或關鍵成員> 核對發動條件（隊長／戰友／成員／系列），避免重複配卡。
9. 多租戶記憶規則：tos_remember 寫入的筆記屬於**呼叫者個人私有**（與其他使用者完全隔離）；tos_recall 與 tos_get_card 附註可讀取**共用知識層＋自己的私有筆記**，一般使用者對共用層僅唯讀（管理員可用 shared=true 或 tos_note_promote 維護）。學到新知識、發現資料有誤或使用者親自確認事實時可用 tos_remember 記錄（使用者確認設 status=confirmed）；筆記非官方資料，衝突時以遊戲內文字為準。`
