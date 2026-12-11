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
		case "tos_render_image":
			tools[i].ServerDisabled = true
		case "tos_checkup_profile", "tos_checkup_rank":
			// hosted：需在帳號中心綁定健檢；工具永遠可見，未綁定時回引導訊息。
			name := tools[i].Name
			if name == "tos_checkup_profile" {
				tools[i].Description = "讀取你在健檢中心綁定的背包快照（暱稱、卡片數、滿等張數與卡片清單）。需先在 https://tos-ai.app/account/checkup 以 UID 與活動驗證碼綁定。"
			} else {
				tools[i].Description = "個人化極限通關排行：把你的背包與指定關卡的彙整隊伍比對，列出可組出的隊長／隊伍與缺卡最少的候選。需先在 https://tos-ai.app/account/checkup 綁定健檢中心。"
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
					return hostedCheckupProfile(api, uid, argInt(args, "limit", 30))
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
		tools[i].Timeout = 90 * time.Second
	}
	return mcp.FilterVisible(tools, admin)
}

// serveMCPInstructions 是遠端多租戶服務隨 initialize 回覆給 client 的系統提示（design-spec §6、integration-spec §5）。
const serveMCPInstructions = `神魔之塔攻略資料庫（tos-ai.app 遠端多租戶服務；資料來自繁體中文維基、巴哈姆特神魔板與 tos-tools 社群資料，定期自動更新）。
使用建議：
1. 先 tos_get_stage / tos_search 確認關卡與敵人技能的正確名稱。
2. 以 tos_counters 查詢敵技家族的破解手段（硬解卡片標籤＋軟解策略）。
3. 以 tos_find_cards_by_tag / tos_search 找出實際可用的卡片，注意屬性、種族、空間限制。
4. 組隊建議務必核對：卡片是否存在於資料庫、技能是否對應敵技、隊伍限制是否滿足。
5. 攻略圖卡生成僅限本機版提供；個人背包健檢已在遠端服務開放——tos_checkup_profile／tos_checkup_rank 需先請使用者到 https://tos-ai.app/account/checkup 以 UID 與活動驗證碼綁定（僅能查自己的背包），tos_checkup_popular 免綁定即可查全體統計。若使用者需要生成圖卡，再指引使用本機版 tos-tool CLI／本機 MCP。
6. 需要「實際通關隊伍」時用 tos_extreme_rank（巴哈彙整串＋Google 試算表的極限通關投稿）。同名挑戰任務每月各一筆，直接用 stage_id 最準。
7. 社群知識（巴哈神魔板）：玩家黑話用語先查 tos_terms；轉珠／組隊技巧、當前版本玩法與隊伍類型、活動攻略心得用 tos_forum_search 檢索、tos_forum_get 讀第一樓全文。社群內容是玩家觀點、新舊混雜：機制與數值以 tos_get_stage／tos_counters 為準，引用時標注文章時間或現行／歷史分類。
8. 隊伍技（team_skills）：組隊或解盾前先 tos_team_skill card=<隊長或關鍵成員> 讀原文與發動條件，或 query=<關鍵字>；發動條件（隊長／戰友／成員／系列）必須逐條核對，tos_get_card 也會附帶 team_skills 與相關筆記。
9. 多租戶記憶規則：tos_remember 寫入的筆記屬於**呼叫者個人私有**（與其他使用者完全隔離）；tos_recall 與 tos_get_card 附註可讀取**共用知識層＋自己的私有筆記**，一般使用者對共用層僅唯讀（管理員可用 shared=true 或 tos_note_promote 維護）。學到新知識、發現資料有誤或使用者親自確認事實時可用 tos_remember 記錄（使用者確認設 status=confirmed）；筆記非官方資料，衝突時以遊戲內文字為準。`
