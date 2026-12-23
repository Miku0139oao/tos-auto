<div align="center">

<img src="assets/icon.png" width="84" height="84" alt="tos-auto">

# 神魔之塔 AI 攻略助手（tos-copilot）

**用一句話查卡片、逐波敵技、解盾對策、巴哈極限通關與個人背包組隊**

[![CI](https://github.com/Miku0139oao/tos-auto/actions/workflows/ci.yml/badge.svg)](https://github.com/Miku0139oao/tos-auto/actions/workflows/ci.yml)
[![Go 1.27+](https://img.shields.io/badge/Go-1.27+-00ADD8?logo=go&logoColor=white)](go.mod)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE)

[**🌐 官方網站**](https://tos-ai.app/) · [**💬 直接開始對話**](https://chat.tos-ai.app/) · [**🛠️ 本機編譯與自建**](#建置)

</div>

---

本 repo 開源 **MCP server 與工具**：純 Go 單檔的 `tos-tool`（CLI＋stdio MCP）、資料抓取與刷新引擎、圖卡渲染、`SKILL.md` 攻略思維框架。託管網站 [tos-ai.app](https://tos-ai.app/) 的前端與後端（帳號、HTTP MCP 服務、管理後台）是獨立的私有專案，不在本 repo。

不做模型微調、不靠 AI 硬背數值：`tos-copilot` 把維基、官方資料表、巴哈攻略、隊伍技與圖卡生成放進**自動同步的 SQLite 資料庫＋26 個 MCP 工具**（`tos-tool cron` 背景每 2 小時維基增量、每日 04:30 完整刷新、官方資料與官網消息依排程同步、關卡調整與社群快掃），讓現行 LLM 直接交叉查證並給出可驗證的組隊建議。

## 你想怎麼開始？

| 身份 / 需求 | 推薦方式 | 入口 |
|---|---|---|
| 🎮 **一般玩家**：開網頁就能問關卡、查卡、看通關隊伍 | 直接使用託管 Web 對話＋健檢組隊分析 | [chat.tos-ai.app](https://chat.tos-ai.app/) ｜ [官方網站](https://tos-ai.app/) |
| 🤖 **接自己的 AI**：Claude Code、Codex、Cursor 等 | 連接免建庫的**遠端 HTTP MCP**（取得 Token 即用），或本機 stdio MCP | [遠端 MCP 設定](#連接遠端-mcp免建庫最快上手) ｜ [本機 MCP](#2-連接本機-mcpstdio) |
| 🛠️ **開發者 / 離線玩家** | 編譯純 Go 單檔（零 CGO、免 Node），跑本機 CLI 或 `tos-tool mcp` | [本機建置與 CLI](#建置) |

---

## 核心能力

- **完整且即時校對的資料底座**
  收錄 **5,203 張卡片**、**16,174 條技能**（含 **10,264 條敵技**，敵技家族覆蓋率 **98.3%**）、**11,862 個關卡**（98,547 波次與場景技／回合限制）、**1,101 種龍刻／武裝**、**68 張時光牌**、**4,983 條隊伍技**與 **5,497 筆別名**，並以官方 `gameAsset` 自動交叉驗算三圍與 CD。
- **會看「體系、形態與替代」的解盾引擎**
  輸入俗稱或別名自動展開；辨識進化／變身／合體／戰前形態切換；提醒隊伍技發動閘門（純色、純種族、雙隊長同名等）；比對背包時自動納入等效卡並推薦同標籤替代卡。
- **社群真實通關與攻略語料**
  整合巴哈神魔板「通關隊長彙整」試算表、攻略／精華串與 **7,600+ 則彙整回文**（搜尋角色名會自動展開卡片編號），加上社群術語表與 `SKILL.md` 判讀規則。
- **確定性攻略圖卡**
  可將角色卡面、敵技解盾卡與逐波關卡簡報直接渲染為可分享的 SVG 與 PNG 圖卡。
- **跨對話知識記憶（Agent Notes）**
  以 `tos_remember`／`tos_recall` 寫入與召回遊戲知識、更正與使用者確認；`tos_get_card` 會自動附掛相關筆記。託管服務另提供私人筆記與投稿共用層的審核流程（見 `tos_propose_note`）。

<details>
<summary>📸 預覽生成的攻略圖卡（隨 GitHub 深色／淺色模式自動切換）</summary>

<br>

| 敵技解盾圖卡（`tos_render_image`） | 角色資料圖卡（`tos-tool image card`） |
| :---: | :---: |
| <picture><source media="(prefers-color-scheme: dark)" srcset="assets/readme/enemy-1c11aaf6.svg"><source media="(prefers-color-scheme: light)" srcset="assets/readme/enemy-1c11aaf6-light.svg"><img alt="拼圖盾敵技攻略圖卡預覽" src="assets/readme/enemy-1c11aaf6.svg" width="380"></picture> | <picture><source media="(prefers-color-scheme: dark)" srcset="assets/readme/card-2770.svg"><source media="(prefers-color-scheme: light)" srcset="assets/readme/card-2770-light.svg"><img alt="染香綺狐妲己角色圖卡預覽" src="assets/readme/card-2770.svg" width="380"></picture> |

</details>

---

## 連接遠端 MCP（免建庫，最快上手）

不想自己抓維基建立本機資料庫（首次全量約 10–20 分鐘），可直接使用託管於 [`https://tos-ai.app/mcp`](https://tos-ai.app/) 的 Streamable HTTP MCP 服務，資料庫自動同步。

1. 前往 [官方網站](https://tos-ai.app/) 登入（支援 Discord 一鍵建帳／登入、Passkey 與帳號密碼）。
2. 建立具名 Bearer Token（`tos_…`，明碼僅顯示一次）。
3. 把下方 `YOUR_TOKEN` 換成 Token（或設定環境變數 `TOS_MCP_TOKEN`）。

```bash
# Claude Code
claude mcp add --transport http tos-copilot https://tos-ai.app/mcp -H "Authorization: Bearer YOUR_TOKEN"
```

```bash
# Antigravity CLI
agy mcp add --type http -H "Authorization: Bearer YOUR_TOKEN" tos-copilot https://tos-ai.app/mcp
```

```toml
# Codex CLI（~/.codex/config.toml，搭配環境變數 TOS_MCP_TOKEN）
[mcp_servers.tos-copilot]
url = "https://tos-ai.app/mcp"
bearer_token_env_var = "TOS_MCP_TOKEN"
```

```json
// Cursor（.cursor/mcp.json）
{
  "mcpServers": {
    "tos-copilot": {
      "url": "https://tos-ai.app/mcp",
      "headers": { "Authorization": "Bearer ${env:TOS_MCP_TOKEN}" }
    }
  }
}
```

```json
// oh-my-pi（omp）
{
  "mcpServers": {
    "tos-copilot": {
      "type": "http",
      "url": "https://tos-ai.app/mcp",
      "headers": { "Authorization": "Bearer ${TOS_MCP_TOKEN}" }
    }
  }
}
```

<details>
<summary>以 <code>curl</code> 測試端點</summary>

```bash
curl -s https://tos-ai.app/mcp \
  -H "Authorization: Bearer $TOS_MCP_TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}'
```

- 遠端服務的配額、帳號中心與管理後台為託管服務的一部分，原始碼不在此 repo；工具的可見性與配額由伺服器端控管。
- 本機 `tos-tool mcp` 直接使用本機 SQLite 資料庫，不需要 Token。

</details>

---

## MCP 工具一覽

本機 `tos-tool mcp`（stdio）提供 **26 個工具**；託管遠端版依帳號權限開放其中工具。

| 領域 | 工具名稱 | 主要用途 |
|---|---|---|
| **圖鑑與關卡** | `tos_search` | 全文檢索卡片、技能、關卡、時光牌（`chronon`；可用官方編號 1–68 如 `26`／`26號`／`#26` 或社群簡稱如 `拉普牌`、`迴避牌`、`莎士比亞牌`；另自動併入從巴哈回文語料（以通關彙整串為主）學到的簡稱，如 `司刻牌`→#32、`普羅牌`→#54、`曼陀羅牌`→#62，見 `timecard_nicknames`）與龍刻／武裝（`dragonware`），支援屬性／種族／星數／空間篩選；帶 `kind=chronon`／`dragonware` 且不給 `query` 時列出全部 |
| | `tos_get_card` | 卡片三圍、主動／隊長／隊伍技、現代高星變體提醒、進化／變身／合體／切換形態、推薦龍刻與時光牌、相關筆記（可帶 `id` 卡片編號，也接受名稱或別名） |
| | `tos_get_skill` | 技能／敵技完整效果與持有卡片；技能可帶名稱或數字編號——數字優先比對敵技維基編號（波次 `es_ids`／`skill.src_id`），查無才比對 `skill.id`；也接受頁面式引用（`場景技能/<編號>`、`敵人技能/<編號>`、`Template:WS…`／`Template:ES…`）；查無時附相近技能建議，撞號時附 `numeric_note` |
| | `tos_get_stage` / `tos_list_stages` | 關卡逐波敵人（含回合 `round`、場景技、入場限制／成就／獎勵；`stage` 可帶搜尋結果的數字 id）、官方近期臨時調整紀錄 `official_adjustments` 與最新關卡列表 |
| | `tos_enemy_skills` | 敵技檢索與所屬家族成員 |
| **解盾與圖卡** | `tos_counters` | 依敵技反查機制說明、硬解卡片標籤（含代表卡）與軟解策略 |
| | `tos_find_cards_by_tag` | 依功能標籤找卡（如 `ignore-puzzle-shield`、`fixed-board`） |
| | `tos_team_skill` | 查詢隊伍技原文、發動條件閘門與同效卡片（`also_on`） |
| | `tos_render_image` | 生成卡片／敵技／關卡攻略圖卡（預設 PNG；`png:false` 取 SVG）；敵技圖示優先取官方 asset bundle（僅本機快取、不入 repo），失敗才退回維基圖示 |
| **社群與排行** | `tos_extreme_rank` | 巴哈「通關隊長彙整」關卡熱門隊長／隊員排行與單卡出場紀錄；stage 模式帶 `teams=true` 或 `team_card=<編號>` 可看投稿隊伍明細（樓層、巴哈回文作者 `floor_author`、成員與卡名）；背景每 5 分鐘自動同步新回文；`threads[]` 附 `new_reply_count`／`new_replies`（比試算表新的回文摘要，提示必要時 `tos_forum_get live=true` 讀最新回文） |
| | `tos_forum_search` / `tos_forum_get` | 巴哈神魔板攻略文章檢索（DB 模式角色名自動展開卡號）與一樓全文＋回文（`reply_posts`，上限 1,000 則）；帶 `live:true` 即時查巴哈站內搜尋（原關鍵字直接送巴哈、不展開卡號；多詞由站方寬鬆比對、任一詞命中即列入；type 以子板名稱包含比對；附摘要片段與總筆數，query 上限 80 字；標題與回文都會命中，`article_type=reply` 時 `floor` 為樓層、`related=true` 是同串其他命中）／即時讀討論串（第一樓＋回文；非「彙整」串預設只抓回文第一頁並標 `replies_partial`，`all_replies:true` 或 `max_pages>1` 才逐頁、上限 30 頁；不寫入資料庫，60 秒快取＋節流）——agent 遇到站內未收錄的新簡稱／新詞／新文章時可直接去抓 |
| | `tos_terms` | 社群黑話、簡稱與玩法術語辭典 |
| **官方消息** | `tos_official_news` | 神魔之塔官方網站（towerofsaviors.com）的公告、新聞稿、版本更新、遊戲新聞與每週「慶祝活動」等全部官方分類（約 3,400 篇；背景依官方發佈時段排程同步、每週 diff 全量對帳）：不帶 `id` 時依 `category`／`query`／`since` 查最新消息（附分類統計），帶 `id` 回傳單篇全文；回應附資料更新時間（`data_synced_at`／`data_synced_ago`／`data_synced_age_minutes`／`data_full_synced_at`；即時查詢：`fetched_at`）供模型判斷時效；`live:true` 直接呼叫官方公開 API 即時查詢（單次 1 個請求、60 秒快取＋節流）；引用時附官網原文 `url` |
| **健檢與記憶** | `tos_checkup_profile` / `tos_checkup_rank` | 個人背包快照（`card_count` / `copy_count` 與屬性標籤過濾）與個人化組隊排行（含等效卡與替換推薦；替代候選同系列優先 `same_series`） |
| | `tos_checkup_popular` | 健檢中心全體常用隊長與建議組合（免綁定） |
| | `tos_remember` / `tos_recall` | 寫入／檢索 Agent 知識筆記（`confirmed` 優先並累計命中數；`tos_get_card` 自動附掛）。本機模式寫入的筆記直接屬於本機共用層；託管遠端模式寫入私人筆記，可帶 `propose:true` 一步投稿共用層審核 |
| | `tos_propose_note` | 把私人筆記投稿共用知識層（`action=submit` 預設／`withdraw` 撤回）：採納後全體可用、退回維持私人，結果以站內通知告知。本機模式回傳說明（本機筆記本來就是共用層） |
| **養成計算** | `tos_level_calc` | 召喚師等級／經驗值計算機（巴哈 TW2417 試算表 v2.7，1–2000 等）：升到目標等級或隊伍空間所需場次、所需體力與需回體次數（約，已扣升等回體）、打 N 場會到幾等、單場經驗加成換算（公會等級／Terry／經驗瓶）與等級的體力上限／隊伍空間查詢 |
| **維護與管理** | `tos_db_stats`、`tos_extreme_refresh`、`tos_forum_refresh` | 資料庫新鮮度統計、即時抓取極限彙整與巴哈討論串（`tos_extreme_refresh` 的 thread 模式只接受已收錄的「通關隊長彙整」討論串，本機模式可帶任意 thread／keyword；託管遠端服務 thread 模式同上、keyword 全量匯入限管理員；同串成功更新後 5 分鐘冷卻、全域觸發間隔 30 秒） |
| | `tos_refresh` | 強制觸發資料刷新（背景執行，立即回傳；與 `tos-tool refresh …` 同路徑）：`job=delta`（維基增量，預設）／`official`（官方 gameAsset）／`news`（官方消息）／`weekly`（完整刷新）；以 `action=status` 查進度，與 cron 共用防重入鎖。僅能刷新來源現有內容（維基未更新或官方表無文字時不會變出新文字） |

> **本機 vs 遠端**：本機 `tos-tool mcp` 不需要 Token，工具直接查本機 SQLite、圖卡輸出至本機目錄。託管遠端 MCP 的認證、配額、個人筆記隔離與審核後台由私有後端負責，使用的工具介面與本 repo 一致。

---

## 建置

需要 **Go 1.27+**（[`go.mod`](go.mod) 指定 `1.27.4`；資料庫使用純 Go SQLite `modernc.org/sqlite`，**無 CGO、免 Node.js**）。

```bash
# 編譯主要執行檔（Windows 請改為 .exe）
go build -o bin/tos-scraper ./cmd/scraper
go build -o bin/tos-tool    ./cmd/tos-tool
go build -o bin/tos-seed    ./cmd/tos-seed

# 執行測試
go test ./...
```

### 1. 建立本機資料庫

```bash
# 首次全量抓取繁中維基（約 10–20 分鐘，含禮貌延遲）
bin/tos-scraper --full

# 日後每週增量更新（預設近 8 天變更並重算受影響標籤）
bin/tos-scraper --incremental
```

<details>
<summary>建庫參數與抓取範圍說明</summary>

- 常用參數：`--db <路徑>`（預設 `data/tos.db`）、`--only cards,skills,enemies,stages`、`--days N`、`--delay 300ms`、`--limit N`（開發用）、`--verbose`。
- 抓取資料表包含 `{{召喚獸}}` 模板、`Template:技能`、`Template:敵人技能`、`{{關卡數據}}` 與全站重定向別名；增量模式透過 `list=recentchanges` 僅重解近期異動頁面並刷新敵技家族。

</details>

### 2. 連接本機 MCP（stdio）

Claude Code / Cursor `.mcp.json`（Windows 建議寫絕對路徑）：

```json
{
  "mcpServers": {
    "tos-copilot": {
      "command": "/path/to/tos-auto/bin/tos-tool",
      "args": ["mcp"]
    }
  }
}
```

或使用 Claude Code CLI：

```bash
claude mcp add --transport stdio tos-copilot -- /path/to/tos-auto/bin/tos-tool mcp
```

### 3. 常用 CLI 子命令

所有查詢子命令皆支援 `--db <路徑>`（或環境變數 `TOS_DB`）與 `--json` 結構化輸出：

```bash
# 圖鑑、關卡與解盾
bin/tos-tool search 無視拼圖盾                     # 全文檢索卡片／技能／關卡／時光牌／龍刻
bin/tos-tool card 莫莉                             # 卡片完整資訊（含隊伍技、龍刻、切換形態）
bin/tos-tool stage 誓言的重量                       # 逐波敵人、敵技與場景限制
bin/tos-tool counters 拼圖盾                       # 硬解標籤與軟解策略
bin/tos-tool stats                                 # 資料筆數與新鮮度統計

# 圖卡生成（預設輸出至 assets/generated/）
bin/tos-tool image enemy 拼圖盾 --png              # 輸出 SVG ＋ PNG
bin/tos-tool image card 莫莉
bin/tos-tool image stage 誓言的重量

# 隊伍技、極限通關、巴哈與健檢
bin/tos-tool team-skill 莫莉                       # 隊伍技查證（team-skill fetch 可從 tos-tools 同步）
bin/tos-tool level-calc --level 1062 --exp 126382 --target-level 1089 --exp-per-run 160380 --stamina-per-run 120  # 召喚師等級計算機（升等場次／回體次數）
bin/tos-tool extreme rank --stage 為歌姬獻上喝采     # 極限通關隊長／成員排行（extreme import 匯入）
bin/tos-tool forum search 深雪                     # 巴哈攻略檢索（自動展開角色卡號；--live 即時查巴哈站內搜尋）
bin/tos-tool news list --category 慶祝活動 --since 2026-12-01   # 官方網站消息（news fetch 同步／news status／news get <id>）
bin/tos-tool checkup login --uid <UID>             # 綁定健檢後可用 checkup import / checkup rank

# 規則校正與共用筆記維護
bin/tos-tool tag-ui --open                         # 啟動本機互動式敵技／卡片標籤工作台
bin/tos-tool retag                                 # 依最新 parser 規則離線重算標籤與 FTS5
bin/tos-tool seed-notes                            # 冪等寫入預設共用高價值機制筆記
bin/tos-tool refresh weekly --json                 # 完整刷新（維基增量→官方→隊伍技→論壇；cron 同路徑）
bin/tos-tool cron                                  # 長駐排程器：背景自動刷新、預覽掃描、官方消息同步、canary 等
```

<details>
<summary>進階：官方 gameAsset 交叉校對、極限對位細節與每週自動化排程</summary>

- **官方客戶端資料表（`official`）**：`cron` 每日 00:05／05:15 更新官方資料並交叉比對三圍、進化邊與 CD；手動操作可用 `tos-tool official fetch --import`、`official status`（金鑰欄位自動遮蔽）、`official list`、`official show <table> [id]`、`official diff`、`official version [--check]`（設定版本 vs 商店最新）、`official keys status|apply --candidates FILE`、`official floors …`（地板劇情腳本線）、`official preview …`（官方波次資料線）。換版時可透過 `TOS_OFFICIAL_VERSION`／`TOS_OFFICIAL_VERSION_KEY` 覆寫；版本金鑰候選由私有工具 `tos-keys`（APK 拆包，不隨本 repo 發布）產出，`official keys apply` 逐一以官方端點驗證後寫入 `official_config`；`cron` 每日 06:30 比對商店最新版本，商店較新時自動抽取候選並套用後立即更新官方資料（`TOS_OFFICIAL_KEYS_AUTO=0` 停用、`TOS_KEYS_BIN` 覆寫工具路徑，預設 `/usr/local/bin/tos-keys`）。官方原始數值僅保留於本機資料庫，**不隨 repo 或 `tos-seed` 散布**。
- **關卡調整偵測（波次線）**：官方偶爾會在版本號不變時臨時調整關卡（例如公告後把第 3、4 波的敵技對調），熱修檔案與版本號都不會反映。`cron` 每日 10:30／16:30／22:30 跑全量波次掃描（`tos-tool refresh preview` 同路徑），以內容 SHA-256 比對上次入庫資料，一有變更就寫入調整紀錄並發 Discord 告警；事後可用 `tos-tool official adjustments [--floor N] [--since 720h] [--json]` 查詢，每筆含一句話摘要、逐欄位差異與新舊原文。掃描範圍除官方 floorIndex 全數樓層外，還自動併入 `missionEvent` 佈告任務發現的進行中活動樓層。活動關常在 22:00／00:00（SGT）開放，`cron` 在整點起每 5 分鐘另跑只含活動樓層的**快掃**（`tos-tool refresh events`，十餘關、數秒），開關後幾分鐘內就有波次資料。調整紀錄同時保存由任務標題解析的關卡名，`tos_get_stage` 會對近半年的調整附上 `official_adjustments`（floorId 與維基 stage id 不是同一編號，以關卡名對位）。
- **極限通關與巴哈爬取**：`extreme import` 抓巴哈 `bsn=23805`「通關隊長彙整」Google 試算表；`extreme reimport` 可僅重跑關卡對位不重抓網頁；`forum crawl`／`forum backfill`／`forum thread <id> --fetch` 抓手機版 `m.gamer.com.tw` 第一樓與彙整串回文。`forum search --live`／`forum thread <id> --live`（MCP：`tos_forum_search`／`tos_forum_get` 帶 `live:true`）改走巴哈站內搜尋 API（`api.gamer.com.tw/forum/v2/search.php`，附摘要片段；直接送原關鍵字、不展開卡號，多詞由站方寬鬆比對（任一詞命中即列入），關鍵字上限 80 字；type 以子板名稱包含比對、最多掃 3 頁；標題與回文都會命中，`article_type=reply` 時 `floor` 為樓層、`related=true` 是同串其他命中）與即時讀串（預設只抓回文第一頁，標題含「彙整」或 `all_replies=true`／`max_pages>1` 才逐頁、上限 30 頁），不寫入資料庫——agent 遇到不確定的社群說法（新簡稱、新詞）時可直接即時去抓，結果快取 60 秒並節流。`cron` 另外整日每 5 分鐘跑**彙整串快掃**（`tos-tool refresh forum-hot` 同路徑）：只看板最新列表裡標題含「彙整」的討論串，回覆數比已收錄多（或尚未收錄）的才抓，已收錄者只補抓尾端頁面（約 2 個請求）——通關隊長彙整的回文（如剛開放活動關的投稿）通常幾分鐘內就能被 `tos_forum_search`／`tos_forum_get` 查到，不用等每日 04:30 的完整刷新。快掃（與每日完整刷新的論壇段）結束後會**冪等重建社群時光牌簡稱表 `timecard_nicknames`**（語料是 `forum_replies` 內文含「牌」的全部回文，以通關彙整串為主；`tos-tool refresh nicknames` 可單獨重建，只讀本機語料、不發網路請求）：以「時光牌：32 司刻牌」明確標籤、回文 rank code（`11231/32/1`）搭配唯一簡稱、以及「32號迴避牌」「59莎士比亞牌」相鄰寫法等訊號加權挖掘（細節見 `internal/chronon`），`tos_search`／`tos_counters`／攻略建議的時光牌檢索會自動併入學到的簡稱；靜態策展清單（拉普牌、司牌、迴避牌、莎士比亞牌）為覆寫，衝突時以策展為準。`cron` 每 5 分鐘（錯開 2 分鐘）另跑**極限通關彙整快掃**（`tos-tool refresh extreme-hot` 同路徑）：只收錄標題含「通關隊長彙整」的系列串（其他「彙整」字樣的討論串不匯入），對論壇有新回文、超過 24 小時未匯入、上次失敗或尚未匯入的串，重抓第一樓連結的 Google 試算表並重建極限通關隊伍與樓層作者對位；同一串重試仍失敗不重複告警，沒有需要刷新的串時不發任何網路請求。
- **官方網站消息（`official_news`）**：來源是官網（WordPress.com 託管）的公開 REST API，不用登入。`cron` **依官方發佈時段排程**增量同步（`tos-tool refresh news` 同路徑）：分析 2025-12～2026-12 的發佈時間，官網發文集中在平日白天——週四 17:00 新聞稿、週五 18:00／18:05 前後慶祝活動與公告（18:xx～19:12 零散）、週一 09:53–12:26 故事批次與 12:00–13:00 版本更新、週二至週四零散日間；近一年週末 0 篇發文（上次週末發文是 2024-07）。排程共 11 條 cron 運算式、每週 25 次：週四 17:05；週五 18:05／18:35／19:05；週一 09:55／11:50／12:05／13:05；平日 10:05／15:05；每日 21:05——以近一年 289 篇模擬，中位數約 5 分鐘入庫、94% 在 3 小時內。每次增量只發 1 個請求（`modified_after` 游標往回多看 1 分鐘重疊；無變更時仍會冪等重抓最新 1 篇）。
  **全量對帳走 diff**：第一次（DB 為空）整頁下載全部文章（依發佈時間新到舊分頁，每頁 100 篇約 34 頁、約 2–3 分鐘）；之後每 7 天自動對帳只列 `ID,date,modified`（每頁回應僅數 KB），與 DB 比對後只逐篇重抓新增或修改的文章（超過 50 篇才退回整頁全量下載）。對帳時 DB 有但清單沒看到的文章會逐篇向官方確認：404 才刪，仍存在（分頁期間位移）就保留並更新；API 回報 0 篇、回報篇數與取得篇數對不上或資料庫為空時不刪除、也不更新全量時間。增量與對帳都以 `modified` 最大值當水位。**查詢只讀本機 DB、不連外網**；只有背景同步與 MCP 明確帶 `live:true` 的即時查詢會呼叫官方公開 API。內文入庫前以白名單清理（只留安全標籤與屬性；`<script>`／`style`／事件屬性／`class` 全丟，非 YouTube 的 iframe 丟棄、YouTube 改寫為 `youtube-nocookie.com`；超過 200 層的巢狀壓平、巢狀 `<a>` 拆殼），圖片改寫成 `i0.wp.com`（WordPress.com 圖片 CDN）的 `w=1200` 縮圖，文章依官方分類挑主要顯示分類（標題以「慶祝活動」開頭者歸「慶祝活動」系列）。`tos_official_news` 工具讀這份資料，MCP 回應會附資料更新時間（`data_synced_at` 台灣時間、`data_synced_ago` 距今、`data_synced_age_minutes`、`data_full_synced_at` 最近完整對帳；`live:true`：`fetched_at` 即時查詢時間），note 也寫明同步時間，讓模型據此向使用者說明時效、並判斷是否改帶 `live:true`。
- **CJK 全文檢索**：針對無分詞環境預先以漢字 unigram ＋ 相鄰 bigram ＋ 英數詞建立 FTS5 索引；查詢先 AND 全部 token，無結果時退回 ≥2 字詞的 OR 與回文 LIKE。
- **高頻與專項刷新（`tos-tool refresh <子命令>`）**：`weekly`（完整刷新）、`delta`（維基增量，每 2 小時）、`official`、`preview`（波次預覽專項掃描）、`events`（活動樓層快掃）、`forum-hot`（彙整串快掃）、`extreme-hot`（極限通關彙整快掃）、`news`（官方消息）、`nicknames`（重建時光牌簡稱表），各子命令與 `cron` 使用同一路徑與防重入鎖。
- **每週排程範例（建議搭配 `tos-tool cron` 或系統排程）**：
  ```bash
  # Linux/macOS cron（每週一 06:00 增量更新）
  0 6 * * 1 cd /path/to/tos-auto && bin/tos-scraper --incremental --days 8
  ```

</details>

---

## Agent Skill（給 AI 的攻略思考框架）

[`skills/tos-strategy/SKILL.md`](skills/tos-strategy/SKILL.md) 提供《神魔之塔》標準化破關與組隊流程（讀關卡 → 逐波判讀 → 家族歸類 → 硬解／軟解 → 隊伍閘門檢查 → 風險確認），附帶 5 份按需讀取的參考資料：

- [`references/mechanics.md`](skills/tos-strategy/references/mechanics.md)：敵技家族與雙技能／變身／合體／EP 機制
- [`references/community.md`](skills/tos-strategy/references/community.md) 與 [`references/community-terms.json`](skills/tos-strategy/references/community-terms.json)：巴哈黑話、玩法流派與術語匯入檔
- [`references/cases.md`](skills/tos-strategy/references/cases.md)：真實通關個案與條件閘門誤判範例
- [`references/time-cards.md`](skills/tos-strategy/references/time-cards.md)：全 68 張時光牌效果與配置原則

安裝到專案層（Claude Code 等支援 Agent Skills 的環境）：

```bash
mkdir -p .claude/skills
cp -r skills/tos-strategy .claude/skills/
```

---

## 架構與目錄一覽

```text
┌────────────────────────┐   MediaWiki / 巴哈 / 官方表 / 官網  ┌─────────────────────────────┐
│  cmd/scraper           │ ──────────────────────────────▶ │  data/tos.db (SQLite+FTS5)  │
│  tos-tool refresh/cron │                                 │  卡片・技能・關卡・攻略・筆記 │
└────────────────────────┘                                 └──────────────┬──────────────┘
                                                                          ▼
                                                        ┌───────────────────────────────────┐
                                                        │ 本機 CLI / stdio MCP（26 工具）     │
                                                        │ SVG/PNG 圖卡・tag-ui・retag        │
                                                        └───────────────────────────────────┘
```

<details>
<summary>完整套件與目錄結構</summary>

```text
cmd/scraper/          維基爬蟲（--full / --incremental）
cmd/tos-tool/         主程式（CLI、stdio MCP、tag-ui、retag、cron、news、official、資料刷新）
cmd/tos-seed/         資料庫安全淨化與更新工具（複製遊戲/論壇表，排除個人筆記等私密資料）
internal/cardimage/   卡片圖示／卡面圖磁碟快取與官方 AssetBundle 敵技圖示取用
internal/checkup/     官方健檢 API 串接與等效卡／替代推薦排名引擎
internal/chronon/     從巴哈回文語料挖掘社群時光牌簡稱
internal/db/          SQLite schema、ent 試點、FTS5 檢索與 Agent 筆記
internal/extreme/     巴哈「通關隊長彙整」與 Google 試算表匯入
internal/forum/       巴哈神魔板手機版爬蟲、彙整回文補抓與術語整理
internal/levelcalc/   召喚師等級／經驗值資料表（1–2000 等、公會加成）與升等模擬計算
internal/mcp/         MCP JSON-RPC（stdio）協定實作
internal/model/       核心資料結構（爬蟲、資料庫與查詢工具共用契約）
internal/official/    官方 gameAsset 下載、解密、校對與差異追蹤；波次預覽、floorindex 與版本金鑰驗證套用
internal/officialnews/ 官方網站消息（towerofsaviors.com）同步、HTML 白名單清理與分類衍生
internal/parser/      CJK 分詞、技能規則抽取（rules.go）、敵技家族（taxonomy.go）
internal/refresh/     完整刷新、每日官方更新、資料刷新子行程、官方消息排程與 Canary 檢查
internal/render/      攻略圖卡確定性 SVG 渲染與 manifest
internal/teamskill/   tos-tools 隊伍技與龍刻／武裝純 Go 解析匯入
internal/toolapi/     CLI 與 MCP 共用高階查詢層（含時光牌／龍刻圖鑑檢索）
internal/unityasset/  UnityFS AssetBundle 最小解析（區塊、型別樹、Texture2D／TextAsset）
internal/version/     程式版本集中管理（CLI、MCP 與圖卡 manifest）
internal/wiki/        MediaWiki API client 與關卡／場景注記解析
skills/tos-strategy/  AI Agent 策略知識與參考檔案
（網站前端與後端為獨立私有專案，不含在本 repo）
```

</details>

---

## 資料來源與授權

- **遊戲圖鑑與關卡**：[神魔之塔繁體中文維基](https://tos.fandom.com/zh)（社群維護，CC BY-SA）。本專案僅做結構化擷取與查詢，重製或再散布資料時請遵守維基授權並註明出處。
- **官方數值校對**：官方客戶端 `gameAsset` 資料表與 asset bundle 圖示僅留存於本機資料庫／磁碟快取作為交叉驗證與圖示來源，**不隨 repo 散布**。
- **社群資料**：巴哈姆特神魔之塔板（`bsn=23805`）「通關隊長彙整」及公開攻略討論串、[tos-tools（蒼曜）](https://github.com/tinghan33704/tos-tools) 隊伍技與詞彙分類、[tos-info.app](https://tos-info.app/gallery) 時光牌資料、官方健檢中心（<https://checkup.tosgame.com>；作者遊戲 UID [`347037565`](https://checkup.tosgame.com/case/347037565)，加好友請註明來自 GitHub）。
- **養成計算**：巴哈姆特神魔之塔板 TW2417「[召喚師等級/公會任務計算機](https://forum.gamer.com.tw/Co.php?bsn=23805&sn=4132168)」Google 試算表 v2.7（1–2000 等的升等經驗／累計經驗／體力上限／隊伍空間、公會等級 1–30 經驗加成；1801 等之後的體力上限與隊伍空間為原作者推估）。`tos_level_calc` 內嵌其數值表，並依原表「目標等級」「目標場次」分頁的逐級累計體力（carry）模型計算，回體次數為約數；隊伍空間模式沿用同一跨級累計模型——原表「目標隊伍空間」分頁每級以固定目前體力重算、不累計跨級溢餘，回體次數會與原表不同。
- **官方網站消息**：[神魔之塔官方網站](https://towerofsaviors.com/)的公開貼文（公告、新聞稿、版本更新、遊戲新聞、慶祝活動等），透過 WordPress.com 公開 REST API 同步（`cron` 依官方發佈時段排程增量、每週 diff 全量對帳）；查詢只讀本機 DB、不連官方伺服器，只有背景同步與 MCP 明確帶 `live:true` 的即時查詢會呼叫官方公開 API。著作權屬神魔之塔官方所有，工具輸出皆標示來源並附官網原文連結。
- **程式授權**：程式碼以 [**MIT License**](LICENSE) 開源釋出；`data/tos.db` 與 `assets/generated/` 不隨 repo 散布。
