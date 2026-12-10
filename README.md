<img src="assets/icon.svg" width="64" height="64" alt="">

# 神魔之塔 AI 攻略系統（tos-copilot）

[![CI](https://github.com/Miku0139oao/tos-auto/actions/workflows/ci.yml/badge.svg)](https://github.com/Miku0139oao/tos-auto/actions/workflows/ci.yml)

以「**現行 LLM ＋ Agent Skill（`SKILL.md`）＋ 本地結構化檢索工具（CLI / MCP）**」組成的《神魔之塔》攻略助手。
不做模型微調：知識放在每週可增量更新的 SQLite 資料庫，判斷框架放在 Agent Skill，查詢由單一 Go 二進位提供。

```
┌──────────────────────┐     MediaWiki API      ┌────────────────────────────┐
│ 繁中維基 tos.fandom.com │ ─────────────────────▶ │ cmd/scraper（每週增量）      │
└──────────────────────┘                        └──────────────┬─────────────┘
                                                               ▼
                                                  ┌────────────────────────────┐
                                                  │ data/tos.db（SQLite + FTS5） │
                                                  │ 卡片/技能/敵技/關卡/標籤/別名 │
                                                  └──────────────┬─────────────┘
                                                               ▼
                              ┌────────────────────────────────┴───────────┐
                              │ cmd/tos-tool：CLI ＋ MCP stdio server        │
                              └────────────────────────────────┬───────────┘
                                                               ▼
                              ┌────────────────────────────────────────────┐
                              │ LLM ＋ skills/tos-strategy/SKILL.md 攻略框架 │
                              └────────────────────────────────────────────┘
```

## 目錄結構

```
cmd/scraper/          維基爬蟲與資料庫匯入（全量 / 增量）
cmd/tos-tool/         攻略查詢工具（CLI 與 MCP server 兩種模式）
internal/db/          SQLite schema、upsert、查詢、別名、維護
internal/parser/      CJK 斷詞（FTS5）、技能文字正規化、功能標籤規則、敵技家族登錄表
internal/render/      攻略圖卡 SVG 渲染與 manifest 版本控制
internal/version/     版本常數
internal/wiki/        MediaWiki API client、wikitext 與實體解析
skills/tos-strategy/  SKILL.md（攻略思考框架、解盾對照表、自我驗證規則）
                      references/mechanics.md（進階機制與術語，按需讀取）
assets/generated/     生成圖卡輸出（gitignored）
data/tos.db           建置產物（gitignored）
```

## 建置

需要 Go 1.27+（`go.mod` 指定 1.27.4；SQLite 使用純 Go 驅動 `modernc.org/sqlite`，無 CGO）。

```bash
go build -o bin/tos-scraper ./cmd/scraper     # Windows: bin/tos-scraper.exe
go build -o bin/tos-tool    ./cmd/tos-tool

go test ./...                                  # 單元測試
```

CI：GitHub Actions（`.github/workflows/ci.yml`）會在 push 與 PR 時執行 gofmt 檢查、`go vet`、`go test -count=1 ./...` 與建置，使用 `go.mod` 指定的 Go 版本。

## 建立資料庫

```bash
bin/tos-scraper --full        # 首次全量（約 10–20 分鐘、上千次 API 請求，預設 250ms 禮貌延遲）
bin/tos-scraper --incremental # 每週增量（預設抓近 8 天的變更；--days N 可調）
```

常用參數：`--db 路徑`（預設 `data/tos.db`）、`--only cards,skills,enemies,stages`、`--limit N`（開發用）、`--delay 300ms`、`--verbose`。

爬取內容：

| 來源 | 數量級 | 說明 |
|---|---|---|
| `Template:<編號>`（含 `{{召喚獸}}`） | ~5,200 | 卡片、三圍、技能、進化/變身/合體、昇華 |
| `Template:技能` 內嵌頁 | ~5,700 | 主動技、隊長技、組合技、昇華技（含 EP 制） |
| `Template:敵人技能` 內嵌頁 | ~10,200 | 敵技名稱/效果/詳細說明/家族 link |
| `{{關卡數據}}` 頁面 | ~4,500 頁 | 子關卡、逐波敵人、es 敵技 id、限制與獎勵 |
| 重定向（`prop=redirects`） | ~數千 | 卡片/技能/關卡的俗稱與舊名別名 |

增量策略：以 `list=recentchanges` 找出近 N 天變更頁面 → 只重新解析這些頁面 → 敵技家族全量刷新（成本低、對解盾正確性影響大）→ 重算受影響卡片的標籤 → 補別名。完整重建仍以 `--full` 為準。

## 查詢工具

```bash
bin/tos-tool search 無視拼圖盾                # 全文檢索（卡片/技能/關卡）
bin/tos-tool card 莫莉                        # 卡片詳情（技能、標籤、進化/變身/合體）
bin/tos-tool skill 首消水符石盾 --kind enemy   # 技能/敵技詳情
bin/tos-tool enemy --family 屬性符石盾         # 敵技家族成員
bin/tos-tool stage 誓言的重量                  # 關卡逐波敵人＋每波敵技解析
bin/tos-tool stages --category 地獄級          # 關卡列表（--since 抓每週新關卡）
bin/tos-tool counters 拼圖盾                   # 解盾對照：硬解卡片標籤＋軟解策略
bin/tos-tool tag 固定版面                      # 標籤定義與持有卡片
bin/tos-tool tags --kind enemy                 # 敵技家族清單
bin/tos-tool stats                             # 資料量與資料新鮮度
bin/tos-tool image card 莫莉                   # 攻略圖卡 SVG：角色圖＋三圍＋技能（預設 assets/generated）
bin/tos-tool image enemy 拼圖盾                # 敵技圖卡（效果／解盾對策／標籤）
bin/tos-tool image stage 誓言的重量             # 關卡圖卡（逐波敵人＋敵技＋限制／成就／獎勵）
bin/tos-tool image check                       # 檢查已生成圖卡是否過期
```

所有子命令支援 `--json`（適合程式或 LLM 消費）。資料庫路徑：`--db` > 環境變數 `TOS_DB` > `data/tos.db`。

### 解盾引擎

`internal/parser` 內建兩層知識：

- **敵技家族登錄表**（`taxonomy.go`）：100+ 家族（A 防禦盾類／B 珠害類／C 版面類／D 控制類／E 特殊類），每族含判定關鍵字、維基 link 對映、機制說明與 counters（`card_tag` 硬解標籤＋`strategy` 軟解）。判定優先序：敵技 **name** > **link 家族頁** > **effect 關鍵字**。
- **卡片功能標籤規則**（`rules.go`）：以社群官方詞彙（主動技 300+／隊長技 100+ 個功能標籤）對技能文字做規則抽取，例如「無視拼圖盾」→ `ignore-puzzle-shield`、「固定版面」→ `fixed-board`。卡片標籤 = 主動技＋第二主動技＋隊長技＋昇華效果的文字抽取結果。

`tos-tool counters <敵技>` 會回傳：機制說明 → 每個硬解標籤的**範例卡片** → 軟解策略 → 家族成員。

### 全文檢索（CJK）

SQLite FTS5 沒有中文分詞，入庫時以「漢字 unigram ＋ 相鄰 bigram ＋ 英文/數字詞」預先斷詞；查詢先 AND 全部 token，無結果再退回 OR（只用 ≥2 字的 token，避免單字噪音）。

### 攻略圖卡（生圖）

Agent 查到資料後，可直接把卡片、敵技或關卡渲染成可分享的 SVG 圖卡：

- `tos-tool image card <編號|名稱>`：維基**角色圖**、屬性、三圍、主動技／隊長技／昇華。角色圖取自 `File:<編號>i.png`（320px 縮圖），快取在輸出目錄的 `.cache/`；抓不到圖時自動改用屬性色塊，`--no-image` 可強制不抓圖。
- `tos-tool image enemy <敵技名>`：效果、詳細說明、解盾對策（硬解標籤＋軟解策略）與機制標籤。
- `tos-tool image stage <關卡名>`：**BOSS 代表圖**（取最後一波的卡片圖）、體力／層數／EXP、入場限制、逐波敵人（HP/ATK/CD/DEF，波次屬性優先於卡片屬性）、敵技、關卡成就與通關獎勵（A1–A10／AC1–AC5；卡片編號會解析成名稱，靈魂、金幣等道具原樣顯示）。同名關卡（例如每月「挑戰任務 LV.1」）取**最近更新**的一筆。

輸出為**確定性 SVG**（同資料同版本 → 逐位元組相同；角色圖位元組也納入內容雜湊），預設寫到 `assets/generated/`（`--out-dir` 或 `TOS_IMG_DIR` 可改）。版本控制靠同目錄的 `manifest.json`：每張圖記錄 `data_version`（schema 版本＋爬取時間戳）、內容雜湊、生成時間與檔案大小；重跑時資料未變直接快取，`--force` 可強制重繪（卡片會重新抓角色圖），`tos-tool image check` 列出已過期（資料已更新或檔案遺失）的圖卡。

## MCP 設定（給 Agent 使用）

`tos-tool mcp` 以 stdio 提供 10 個工具：`tos_search`、`tos_get_card`、`tos_get_skill`、`tos_get_stage`、`tos_list_stages`、`tos_enemy_skills`、`tos_counters`、`tos_find_cards_by_tag`、`tos_db_stats`、`tos_render_image`（卡片／敵技／關卡圖卡；輸出目錄讀 `TOS_IMG_DIR`）。

Claude Code 專案範圍 `.mcp.json`（Windows 請用絕對路徑）：

```json
{
  "mcpServers": {
    "tos-copilot": {
      "command": "C:\\path\\to\\tos-auto\\bin\\tos-tool.exe",
      "args": ["mcp"]
    }
  }
}
```

或 CLI：

```bash
claude mcp add --transport stdio tos-copilot -- C:/path/to/bin/tos-tool.exe mcp
```

伺服器實作 legacy MCP（2024-11-05 ~ 2025-11-25，版本回顯）；對 modern `server/discover` 回 `-32601`，官方 client 會自動 fallback。

## Agent Skill

`skills/tos-strategy/SKILL.md` 定義攻略思考框架：讀關卡 → 逐波列敵技 → 家族判定 → 硬解/軟解 → 組隊驗證 → 風險清單 → 自我驗證。
`references/mechanics.md` 收錄完整家族登錄、敵技觸發語法、卡片特殊機制（雙技能/變身/合體/異轉/熔煉/EP/昇華）、關卡資料模型與術語表。

安裝到 Claude Code（專案層）：

```bash
mkdir -p .claude/skills
cp -r skills/tos-strategy .claude/skills/
```

## 每週維護

維基通常在改版當天更新。建議每週排程一次：

```bash
# Linux/macOS cron（每週一 06:00）
0 6 * * 1 cd /path/to/tos-auto && bin/tos-scraper --incremental --days 8

# Windows 工作排程器
schtasks /Create /SC WEEKLY /D MON /TN "tos-scraper" /TR "\"C:\path\to\tos-auto\bin\tos-scraper.exe\" --incremental --days 8" /ST 06:00
```

如果變更頁面超過上限（6000），爬蟲會警告並建議先 `--full` 重建。`tos-tool stats` 可看最近爬取時間。

## 資料來源與授權

- 遊戲資料來源：**神魔之塔繁體中文維基**（<https://tos.fandom.com/zh>，社群維護，CC BY-SA）。本專案只做結構化擷取與查詢，不重新散布原始文本；使用與再散布時請遵守維基授權並註明出處。
- 名詞與功能標籤體系參考社群工具 [`tinghan33704/tos_tools`](https://github.com/tinghan33704/tos_tools) 的公開詞彙。
- 本專案程式碼授權：**MIT**（見 [`LICENSE`](LICENSE)）。維基資料的 CC BY-SA 條款不受此授權取代，重製資料時仍須遵守維基授權。
- `data/tos.db` 為建置產物，不隨 repo 散布。
