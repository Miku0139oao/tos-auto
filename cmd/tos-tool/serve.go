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
		StateKey:            stateKey,
		IPHashKey:           ipKey,
		MCPName:             "tos-copilot",
		MCPVersion:          version.Version,
		MCPInstructions:     serveMCPInstructions,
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

// serveToolsFor 依請求身分套用 serve 模式權限旗標與逾時，並過濾可見工具集。
func serveToolsFor(api *toolapi.API, admin bool) []mcp.Tool {
	tools := append(mcpTools(api), noteAdminMCPTools(api)...)
	for i := range tools {
		switch tools[i].Name {
		case "tos_render_image":
			tools[i].ServerDisabled = true
		case "tos_checkup_profile", "tos_checkup_rank", "tos_checkup_popular":
			tools[i].V1Disabled = true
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
5. 攻略圖卡生成與個人背包健檢功能在遠端服務不提供；若使用者需要生成圖卡或登入健檢中心，請指引使用本機版 tos-tool CLI／本機 MCP。
6. 需要「實際通關隊伍」時用 tos_extreme_rank（巴哈彙整串＋Google 試算表的極限通關投稿）。同名挑戰任務每月各一筆，直接用 stage_id 最準。
7. 社群知識（巴哈神魔板）：玩家黑話用語先查 tos_terms；轉珠／組隊技巧、當前版本玩法與隊伍類型、活動攻略心得用 tos_forum_search 檢索、tos_forum_get 讀第一樓全文。社群內容是玩家觀點、新舊混雜：機制與數值以 tos_get_stage／tos_counters 為準，引用時標注文章時間或現行／歷史分類。
8. 隊伍技（team_skills）：組隊或解盾前先 tos_team_skill card=<隊長或關鍵成員> 讀原文與發動條件，或 query=<關鍵字>；發動條件（隊長／戰友／成員／系列）必須逐條核對，tos_get_card 也會附帶 team_skills 與相關筆記。
9. 多租戶記憶規則：tos_remember 寫入的筆記屬於**呼叫者個人私有**（與其他使用者完全隔離）；tos_recall 與 tos_get_card 附註可讀取**共用知識層＋自己的私有筆記**，一般使用者對共用層僅唯讀（管理員可用 shared=true 或 tos_note_promote 維護）。學到新知識、發現資料有誤或使用者親自確認事實時可用 tos_remember 記錄（使用者確認設 status=confirmed）；筆記非官方資料，衝突時以遊戲內文字為準。`
