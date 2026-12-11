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
	dbPath := fs.String("db", "", "SQLite 資料庫路徑（預設 TOS_DB 或 /srv/tos-ai/data/tos.db）")
	baseURL := fs.String("base-url", "https://tos-ai.app", "對外服務網址")
	if err := fs.Parse(args); err != nil {
		return err
	}
	path := *dbPath
	if path == "" {
		path = os.Getenv("TOS_DB")
	}
	if path == "" {
		path = "/srv/tos-ai/data/tos.db"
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

	// serve 模式的工具集：per-request API；依名稱套用可見性旗標（B 的 tools 檔維持不動）。
	toolsFor := func(api *toolapi.API, admin bool) []mcp.Tool {
		tools := append(mcpTools(api), noteAdminMCPTools(api)...)
		for i := range tools {
			switch tools[i].Name {
			case "tos_render_image":
				tools[i].ServerDisabled = true
			case "tos_checkup_profile", "tos_checkup_rank", "tos_checkup_popular":
				tools[i].V1Disabled = true
			case "tos_extreme_refresh", "tos_forum_refresh", "tos_db_stats":
				tools[i].AdminOnly = true
			}
			tools[i].Timeout = 90 * time.Second
		}
		return mcp.FilterVisible(tools, admin)
	}

	cfg := httpapi.Config{
		BaseURL:             *baseURL,
		DiscordClientID:     os.Getenv("TOS_DISCORD_CLIENT_ID"),
		DiscordClientSecret: os.Getenv("TOS_DISCORD_CLIENT_SECRET"),
		StateKey:            stateKey,
		IPHashKey:           ipKey,
		MCPName:             "tos-copilot",
		MCPVersion:          version.Version,
		MCPInstructions:     mcpInstructions,
	}
	srv := httpapi.New(cfg, d, am, baseAPI, toolsFor, func(format string, a ...any) {
		fmt.Fprintf(os.Stderr, format+"\n", a...)
	})
	defer srv.Close()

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

// cmdRefresh 是每週資料刷新的進入點（由 `tos-tool cron` 的 04:30 排程觸發）。
// 實作在資料層（refresh.RunWeekly，B thread）；尚未接線前明確報錯，避免 cron 靜默失敗。
func cmdRefresh(args []string) error {
	return fmt.Errorf("refresh 尚未接線：等待資料層 refresh.RunWeekly 完成（design-spec §6）")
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
