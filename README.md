<div align="center">

<img src="assets/icon.png" width="84" height="84" alt="tos-auto">

# 神魔之塔 AI 攻略助手（tos-copilot）

**用一句話查卡片、逐波敵技、解盾對策、巴哈極限通關與個人背包組隊**

[![CI](https://github.com/Miku0139oao/tos-auto/actions/workflows/ci.yml/badge.svg)](https://github.com/Miku0139oao/tos-auto/actions/workflows/ci.yml)
[![Go 1.27+](https://img.shields.io/badge/Go-1.27+-00ADD8?logo=go&logoColor=white)](go.mod)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE)

[**🌐 官方網站**](https://tos-ai.app/) · [**💬 直接開始對話**](https://chat.tos-ai.app/) · [**🔑 帳號中心與遠端 MCP**](https://tos-ai.app/account) · [**🛠️ 本機編譯與自建**](#建置)

</div>

---

不做模型微調、不靠 AI 硬背數值：`tos-copilot` 把維基、官方資料表、巴哈攻略、隊伍技與圖卡生成放進**每週自動同步的 SQLite 資料庫＋24 個 MCP 工具**，搭配 `SKILL.md` 攻略思維框架，讓現行 LLM 直接交叉查證並給出可驗證的組隊建議。

## 你想怎麼開始？

| 身份 / 需求 | 推薦方式 | 入口 |
|---|---|---|
| 🎮 **一般玩家**：開網頁就能問關卡、查卡、看通關隊伍 | 直接使用託管 Web 對話＋健檢組隊分析 | [chat.tos-ai.app](https://chat.tos-ai.app/) ｜ [帳號中心](https://tos-ai.app/account) |
| 🤖 **接自己的 AI**：Claude Code、Codex、Cursor 等 | 連接免建庫的**遠端 HTTP MCP**（取得 Token 即用） | [遠端 MCP 設定](#連接遠端-mcp免建庫最快上手)（`https://tos-ai.app/mcp`） |
| 🛠️ **開發者 / 離線玩家 / 自架站點** | 編譯純 Go 單檔（零 CGO、免 Node），跑本機 CLI 或 `serve` | [本機建置與 CLI](#建置) ｜ [自架伺服器](#自行架設伺服器tos-tool-serve) |

---

## 核心能力

- **完整且即時校對的資料底座**
  收錄 **5,200 張卡片**、**16,168 條技能**（含 **10,262 條敵技**，敵技家族覆蓋率 **98.4%**）、**11,850 個關卡**（98,441 波次與場景技／回合限制）、**1,101 種龍刻／武裝**、**68 張時光牌**、**4,900+ 條隊伍技**與 **5,490+ 筆別名**，並以官方 `gameAsset` 自動交叉驗算三圍與 CD。
- **會看「體系、形態與替代」的解盾引擎**
  輸入俗稱或別名自動展開；辨識進化／變身／合體／戰前形態切換；提醒隊伍技發動閘門（純色、純種族、雙隊長同名等）；比對背包時自動納入等效卡並推薦同標籤替代卡。
- **社群真實通關與攻略語料**
  整合巴哈神魔板「通關隊長彙整」試算表、攻略／精華串與 **7,000+ 則彙整回文**（搜尋角色名會自動展開卡片編號），加上社群術語表與 `SKILL.md` 判讀規則。
- **確定性攻略圖卡**
  可將角色卡面、敵技解盾卡與逐波關卡簡報直接渲染為可分享的 SVG 與 PNG 圖卡。
- **跨對話知識記憶（Agent Notes）**
  支援私人筆記（帳號完全隔離）與社群投稿共用知識層（管理員於 `/admin/notes` 審核發布）。

<details>
<summary>📸 預覽生成的攻略圖卡（隨 GitHub 深色／淺色模式自動切換）</summary>

<br>

| 敵技解盾圖卡（`tos_render_image`） | 角色資料圖卡（`tos-tool image card`） |
| :---: | :---: |
| <picture><source media="(prefers-color-scheme: dark)" srcset="site/static/generated/enemy-1c11aaf6.svg"><source media="(prefers-color-scheme: light)" srcset="site/static/generated/enemy-1c11aaf6-light.svg"><img alt="拼圖盾敵技攻略圖卡預覽" src="site/static/generated/enemy-1c11aaf6.svg" width="380"></picture> | <picture><source media="(prefers-color-scheme: dark)" srcset="site/static/generated/card-2770.svg"><source media="(prefers-color-scheme: light)" srcset="site/static/generated/card-2770-light.svg"><img alt="染香綺狐妲己角色圖卡預覽" src="site/static/generated/card-2770.svg" width="380"></picture> |

</details>

---

## 連接遠端 MCP（免建庫，最快上手）

不想自己抓維基建立本機資料庫（首次全量約 10–20 分鐘），可直接使用託管於 [`https://tos-ai.app/mcp`](https://tos-ai.app/account) 的多租戶 Streamable HTTP MCP 服務，資料庫每週自動同步。

### 1. 取得 API Token

1. 前往 [**登入／註冊頁**](https://tos-ai.app/login)（免邀請碼；支援 **Discord 一鍵建帳／登入**、**Passkey 無密碼** 與帳號密碼，註冊時會發給 **8 組一次性恢復碼**）。
2. 進入 [**帳號中心 → API Token**](https://tos-ai.app/account/tokens) 建立具名 Bearer Token（`tos_…`，明碼僅顯示一次）。
3. *（選用）* 到 [**健檢中心綁定**](https://tos-ai.app/account/checkup) 輸入 UID 與遊戲內活動驗證碼，即可啟用個人背包查詢、極限組隊分析（[/account/checkup/analysis](https://tos-ai.app/account/checkup/analysis)）與 `tos_checkup_profile`／`tos_checkup_rank`。

### 2. 加進你的 AI Client

把下方 `YOUR_TOKEN` 換成剛建立的 Token（或設定環境變數 `TOS_MCP_TOKEN`）：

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
<summary>配額、帳號中心功能、curl 測試與 Streamable HTTP 協定細節</summary>

- **配額與傳輸上限**：每人每日 **3,000 次**、每 IP 每日 **5,000 次**、速率 **2 rps（burst 20）**；請求上限 **1 MiB**（不支援 JSON-RPC batch）；工具執行逾時 90 秒（刷新類工具 10 分鐘），帶 `Accept: text/event-stream` 且超過 2 秒自動升級 SSE 並送 `: ping` 心跳；單次輸出超過 64 KiB 自動結構化截斷。
- **帳號中心端點**：
  - `/account/tokens`：管理與撤銷 API Token（伺服器僅存 SHA-256 雜湊）。
  - `/account/sessions`：管理登入裝置、工作階段與 Passkey（WebAuthn）。
  - `/account/notes`：管理個人筆記、投稿到共用層（私人上限 2,000 則／8 MiB）。
  - `/account/checkup` 與 `/account/checkup/analysis`：綁定健檢中心（token 以 AES-256-GCM 加密）與確定性組隊分析頁。
  - `/account/logs`、`/account/export`、`/account/delete`：近 30 日用量與稽核日誌、JSON 匯出、永久刪帳。
- **系統端點**：`GET /healthz`（健康檢查）、`GET /api/session`（同網域服務如 `chat.tos-ai.app` 以 session cookie 換發最長 15 分鐘短效 MCP token；須信任子網域才設 `TOS_COOKIE_DOMAIN`）。
- **以 `curl` 測試端點**：
  ```bash
  curl -s https://tos-ai.app/mcp \
    -H "Authorization: Bearer $TOS_MCP_TOKEN" \
    -H "Content-Type: application/json" \
    -d '{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}'
  ```

</details>

---

## MCP 工具一覽

遠端一般使用者提供 **19 個工具**（管理員 **24 個**）；本機 `tos-tool mcp`（stdio）提供 **22 個工具**。

| 領域 | 工具名稱 | 主要用途 |
|---|---|---|
| **圖鑑與關卡** | `tos_search` | 全文檢索卡片、技能、關卡、時光牌（`chronon`）與龍刻／武裝（`dragonware`），支援屬性／種族／星數／空間篩選 |
| | `tos_get_card` | 卡片三圍、主動／隊長／隊伍技、現代高星變體提醒、進化／變身／合體／切換形態、推薦龍刻與時光牌、相關筆記 |
| | `tos_get_skill` | 技能／敵技完整效果與持有卡片 |
| | `tos_get_stage` / `tos_list_stages` | 關卡逐波敵人（含回合 `round`、場景技、入場限制／成就／獎勵）與最新關卡列表 |
| | `tos_enemy_skills` | 敵技檢索與所屬家族成員 |
| **解盾與圖卡** | `tos_counters` | 依敵技反查機制說明、硬解卡片標籤（含代表卡）與軟解策略 |
| | `tos_find_cards_by_tag` | 依功能標籤找卡（如 `ignore-puzzle-shield`、`fixed-board`） |
| | `tos_team_skill` | 查詢隊伍技原文、發動條件閘門與同效卡片（`also_on`） |
| | `tos_render_image` | 生成卡片／敵技／關卡攻略圖卡（預設 PNG；`png:false` 取 SVG） |
| **社群與排行** | `tos_extreme_rank` | 巴哈「通關隊長彙整」關卡熱門隊長／隊員排行與單卡出場紀錄 |
| | `tos_forum_search` / `tos_forum_get` | 巴哈神魔板攻略文章檢索（角色名自動展開卡號）與一樓全文＋回文（`reply_posts`，上限 1,000 則） |
| | `tos_terms` | 社群黑話、簡稱與玩法術語辭典 |
| **健檢與記憶** | `tos_checkup_profile` / `tos_checkup_rank` | 個人背包快照（`card_count` / `copy_count` 與屬性標籤過濾）與個人化組隊排行（含等效卡與替換推薦） |
| | `tos_checkup_popular` | 健檢中心全體常用隊長與建議組合（免綁定） |
| | `tos_remember` / `tos_recall` | 寫入／檢索 Agent 知識筆記（`confirmed` 優先並累計命中數；`tos_get_card` 自動附掛） |
| **維護與管理** | `tos_db_stats`、`tos_extreme_refresh`、`tos_forum_refresh` | 資料庫新鮮度統計、即時抓取極限彙整與巴哈討論串（遠端限管理員；本機全開放） |
| | `tos_note_promote` / `tos_note_demote` | 將個人筆記發布到共用層或還原（僅遠端管理員；網頁亦可於 `/admin/notes` 審核） |

> **遠端 vs 本機差異**：託管遠端版不需自建 DB、在伺服器端轉檔 PNG 並強制個人筆記／健檢綁定隔離；本機 `tos-tool mcp`（22 工具，不含遠端多租戶管理 `promote`/`demote`）支援離線查詢與本地圖卡輸出。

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
bin/tos-tool extreme rank --stage 為歌姬獻上喝采     # 極限通關隊長／成員排行（extreme import 匯入）
bin/tos-tool forum search 深雪                     # 巴哈攻略檢索（自動展開角色卡號）
bin/tos-tool checkup login --uid <UID>             # 綁定健檢後可用 checkup import / checkup rank

# 規則校正與共用筆記維護
bin/tos-tool tag-ui --open                         # 啟動本機互動式敵技／卡片標籤工作台
bin/tos-tool retag                                 # 依最新 parser 規則離線重算標籤與 FTS5
bin/tos-tool seed-notes                            # 冪等寫入預設共用高價值機制筆記
```

<details>
<summary>進階：官方 gameAsset 交叉校對、極限對位細節與每週自動化排程</summary>

- **官方客戶端資料表（`official`）**：`cron` 每日會在維基之後更新官方資料並交叉比對三圍、進化邊與 CD；手動操作可用 `tos-tool official fetch --import`、`official status`、`official list`、`official show <table> [id]`、`official diff`。換版時可透過 `TOS_OFFICIAL_VERSION`／`TOS_OFFICIAL_VERSION_KEY` 覆寫。官方原始數值僅保留於本機／私有庫，**不隨 repo 或 `tos-seed` 散布**。
- **極限通關與巴哈爬取**：`extreme import` 抓巴哈 `bsn=23805`「通關隊長彙整」Google 試算表；`extreme reimport` 可僅重跑關卡對位不重抓網頁；`forum crawl`／`forum backfill`／`forum thread <id> --fetch` 抓手機版 `m.gamer.com.tw` 第一樓與彙整串回文。
- **CJK 全文檢索**：針對無分詞環境預先以漢字 unigram ＋ 相鄰 bigram ＋ 英數詞建立 FTS5 索引；查詢先 AND 全部 token，無結果時退回 ≥2 字詞的 OR 與回文 LIKE。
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
┌────────────────────────┐     MediaWiki / 巴哈 / 官方表     ┌─────────────────────────────┐
│  cmd/scraper           │ ──────────────────────────────▶ │  data/tos.db (SQLite+FTS5)  │
│  tos-tool refresh/cron │                                 │  卡片・技能・關卡・攻略・筆記 │
└────────────────────────┘                                 └──────────────┬──────────────┘
                                            ┌─────────────────────────────┴─────────────────────────────┐
                                            ▼                                                           ▼
                          ┌───────────────────────────────────┐                     ┌───────────────────────────────────┐
                          │ 本機 CLI / stdio MCP（22 工具）     │                     │ HTTP MCP & 帳號後台（tos-tool serve）│
                          │ SVG/PNG 圖卡・tag-ui・retag        │                     │ Streamable HTTP・OAuth/Passkey・管理│
                          └───────────────────────────────────┘                     └─────────────────┬─────────────────┘
                                                                                                      │
                                                                                    ┌─────────────────▼─────────────────┐
                                                                                    │ site/（SvelteKit 官網與 chat 前端）│
                                                                                    └───────────────────────────────────┘
```

<details>
<summary>完整套件與目錄結構</summary>

```text
cmd/scraper/          維基爬蟲（--full / --incremental）
cmd/tos-tool/         主程式（CLI、stdio MCP、HTTP serve、admin、tag-ui、retag、cron）
cmd/tos-seed/         資料庫安全淨化與更新工具（複製遊戲/論壇表，排除個人私密資料）
internal/auth/        Argon2id、API Token、Session、恢復碼與 WebAuthn Passkey
internal/checkup/     官方健檢 API 串接與等效卡／替代推薦排名引擎
internal/db/          SQLite schema、ent 試點、FTS5 檢索、共用與私人筆記、稽核統計
internal/extreme/     巴哈「通關隊長彙整」與 Google 試算表匯入
internal/forum/       巴哈神魔板手機版爬蟲、彙整回文補抓與術語整理
internal/httpapi/     /mcp、帳號中心網頁（/account/*）與管理後台（/admin/*）
internal/mcp/         MCP JSON-RPC（stdio / HTTP）協定實作
internal/official/    官方 gameAsset 下載、校對與差異追蹤
internal/parser/      CJK 分詞、技能規則抽取（rules.go）、敵技家族（taxonomy.go）
internal/refresh/     每週刷新、每日官方更新與 Canary 檢查
internal/render/      攻略圖卡確定性 SVG 渲染與 manifest
internal/secure/      AES-256-GCM 憑證加密與金鑰派生
internal/teamskill/   tos-tools 隊伍技與龍刻／武裝純 Go 解析匯入
internal/toolapi/     CLI 與 MCP 共用高階查詢層（含時光牌／龍刻圖鑑檢索）
internal/wiki/        MediaWiki API client 與關卡／場景注記解析
site/                 tos-ai.app 介紹頁與 chat.tos-ai.app 網頁聊天介面（SvelteKit）
skills/tos-strategy/  AI Agent 策略知識與參考檔案
```

</details>

---

## 自行架設伺服器（`tos-tool serve`）

建議搭配反向代理（如 Caddy）提供 HTTPS，並讓 `tos-tool serve` 綁定 `127.0.0.1` loopback：

```bash
# 1. 從單機版庫淨化建立伺服器資料庫（加 --skip-forum 可保留目標端既有的論壇與回文）
bin/tos-seed --from data/tos.db --to /var/lib/tos-ai/tos.db --skip-forum

# 2. 建立第一位管理員帳號（密碼自 stdin 讀取）與寫入預置共用筆記
printf 'YourStrongAdminPassword\n' | bin/tos-tool admin bootstrap --username admin --email admin@example.com --db /var/lib/tos-ai/tos.db
bin/tos-tool seed-notes --db /var/lib/tos-ai/tos.db

# 3. 啟動 HTTP MCP ＋ 帳號中心 ／ 管理後台（/admin/overview、/admin/users、/admin/notes、/admin/audit）
TOS_STATE_KEY="$(openssl rand -hex 32)" TOS_IP_HASH_KEY="$(openssl rand -hex 32)" \
  bin/tos-tool serve --addr 127.0.0.1:18080 --base-url https://your-domain.example --db /var/lib/tos-ai/tos.db

# 4. 另開常駐行程執行每週刷新、每日官方更新與巴哈 Canary（可交給 systemd 管理）
bin/tos-tool cron --db /var/lib/tos-ai/tos.db
```

<details>
<summary>環境變數、管理員 CLI 與安全注意事項</summary>

- **必填密鑰（`serve`）**：`TOS_STATE_KEY`、`TOS_IP_HASH_KEY`（皆為 64 位元 hex；**更換 `TOS_STATE_KEY` 會使既有健檢綁定加密 token 失效**）。
- **OAuth 與註冊把關**：`TOS_DISCORD_CLIENT_ID`、`TOS_DISCORD_CLIENT_SECRET`、`TOS_DISCORD_REDIRECT_URI`、`TOS_DISCORD_GUILD_ID`（限定指定 Discord 公會成員才能建立新帳號）、`TOS_INVITE_ONLY=1`（改回邀請制並用 `tos-tool admin invite create` 發碼）。
- **子網域／反向代理／告警**：`TOS_COOKIE_DOMAIN`（僅所有子網域皆受信任時才設定）、`TOS_TRUSTED_IPS`（受信任後端 IP 不佔 per-IP 限流）、`TOS_DISCORD_WEBHOOK`（`cron` 告警用）。
- **管理 CLI**：`tos-tool admin user ...`、`tos-tool admin token revoke`、`tos-tool admin stats`。

</details>

---

## 資料來源與授權

- **遊戲圖鑑與關卡**：[神魔之塔繁體中文維基](https://tos.fandom.com/zh)（社群維護，CC BY-SA）。本專案僅做結構化擷取與查詢，重製或再散布資料時請遵守維基授權並註明出處。
- **官方數值校對**：官方客戶端 `gameAsset` 資料表僅留存於本機與服務資料庫作為交叉驗證，**不隨 repo 散布**。
- **社群資料**：巴哈姆特神魔之塔板（`bsn=23805`）「通關隊長彙整」及公開攻略討論串、[tos-tools（蒼曜）](https://github.com/tinghan33704/tos-tools) 隊伍技與詞彙分類、[tos-info.app](https://tos-info.app/gallery) 時光牌資料、官方健檢中心（<https://checkup.tosgame.com>；作者遊戲 UID [`347037565`](https://checkup.tosgame.com/case/347037565)，加好友請註明來自 GitHub）。
- **程式授權**：程式碼以 [**MIT License**](LICENSE) 開源釋出；`data/tos.db` 與 `assets/generated/` 不隨 repo 散布。
