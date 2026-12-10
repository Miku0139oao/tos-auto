// tos-scraper 從神魔之塔繁體中文維基抓取資料並寫入 SQLite。
//
// 用法：
//
//	tos-scraper --full                # 全量重建（首次使用）
//	tos-scraper --incremental         # 增量更新（每週排程用）
//	tos-scraper --full --only cards   # 只重建卡片（除錯）
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/Miku0139oao/tos-auto/internal/db"
	"github.com/Miku0139oao/tos-auto/internal/wiki"
)

func main() {
	fs := flag.NewFlagSet("tos-scraper", flag.ExitOnError)
	dbPath := fs.String("db", "data/tos.db", "SQLite 資料庫路徑")
	full := fs.Bool("full", false, "全量爬取（重建所有資料）")
	incremental := fs.Bool("incremental", false, "增量更新（抓取近 N 天變更）")
	days := fs.Int("days", 8, "增量更新的回溯天數")
	only := fs.String("only", "", "只處理指定實體：cards,skills,enemies,stages（逗號分隔）")
	limit := fs.Int("limit", 0, "每類實體處理上限（除錯用，0=不限）")
	delay := fs.Duration("delay", 250*time.Millisecond, "兩次 API 請求的最小間隔")
	verbose := fs.Bool("verbose", false, "輸出除錯訊息")
	fs.Usage = func() {
		fmt.Fprintf(os.Stderr, "tos-scraper — 神魔之塔維基資料爬蟲\n\n")
		fs.PrintDefaults()
	}
	fs.Parse(os.Args[1:])

	if !*full && !*incremental {
		fmt.Fprintln(os.Stderr, "請指定 --full 或 --incremental")
		fs.Usage()
		os.Exit(2)
	}

	onlySet := map[string]bool{}
	for _, k := range strings.Split(*only, ",") {
		if k = strings.TrimSpace(k); k != "" {
			onlySet[k] = true
		}
	}
	s := &scraper{
		opts: options{
			only:    onlySet,
			limit:   *limit,
			days:    *days,
			full:    *full,
			verbose: *verbose,
		},
	}
	s.logf = func(format string, args ...any) {
		fmt.Fprintf(os.Stderr, format+"\n", args...)
	}

	database, err := db.Open(*dbPath)
	if err != nil {
		s.logf("錯誤：%v", err)
		os.Exit(1)
	}
	defer database.Close()
	s.db = database

	client := wiki.NewClient()
	client.MinInterval = *delay
	if *verbose {
		client.Logf = s.logf
	}
	s.client = client

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Hour)
	defer cancel()

	start := time.Now()
	if *full {
		err = s.runFull(ctx)
	} else {
		err = s.runIncremental(ctx)
	}
	if err != nil {
		s.logf("錯誤：%v", err)
		os.Exit(1)
	}
	s.logf("完成，耗時 %s", time.Since(start).Round(time.Second))
}

// options 是本次執行的設定。
type options struct {
	only    map[string]bool // 空集合＝全部
	limit   int
	days    int
	full    bool
	verbose bool
}

// want 判斷是否處理某類別（cards/skills/enemies/stages）。
func (o options) want(kind string) bool {
	if len(o.only) == 0 {
		return true
	}
	return o.only[kind]
}
