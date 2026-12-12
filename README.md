<img src="assets/icon.png" width="72" height="72" alt="tos-auto">

# 神魔之塔 AI 攻略系統（tos-copilot）

[![CI](https://github.com/Miku0139oao/tos-auto/actions/workflows/ci.yml/badge.svg)](https://github.com/Miku0139oao/tos-auto/actions/workflows/ci.yml)

以「**現行 LLM ＋ Agent Skill（`SKILL.md`）＋ 結構化檢索工具（遠端 HTTP MCP / 本機 CLI & stdio MCP）**」組成的《神魔之塔》攻略助手。
不做模型微調：知識放在每週自動更新的 SQLite 資料庫，判斷框架放在 Agent Skill，查詢由單一 Go 二進位提供——可直接使用託管於 [`https://tos-ai.app/mcp`](https://tos-ai.app/) 的多租戶遠端 MCP 服務（免建庫），亦可編譯後在本機離線執行。

```
┌──────────────────────┐     MediaWiki API      ┌────────────────────────────┐
│ 繁中維基 tos.fandom.com │ ─────────────────────▶ │ cmd/scraper / tos-tool cron│
└──────────────────────┘                        └──────────────┬─────────────┘
                                                               ▼
                                                  ┌────────────────────────────┐
                                                  │ data/tos.db（SQLite + FTS5） │
                                                  │ 卡片/技能/敵技/關卡/隊伍技/筆記 │
                                                  └──────────────┬─────────────┘
                              ┌──────────────────────────────────┴──────────────────────────────────┐
                              ▼                                                                     ▼
┌───────────────────────────────────────────┐         ┌───────────────────────────────────────────────────────────┐
│ 本機 CLI / stdio MCP（tos-tool mcp）        │         │ 託管遠端 HTTP MCP（https://tos-ai.app/mcp / tos-tool serve）│
│ 全部 22 工具（含圖卡渲染、個人背包健檢）     │         │ Streamable HTTP・多租戶筆記隔離・Passkey/Discord/API Token │
└───────────────────────────────────────────┘         └───────────────────────────────────────────────────────────┘
```

## 託管 MCP 服務（https://tos-ai.app）

不想自己建資料庫（首次全量約 10–20 分鐘、上千次 API 請求）也能直接使用：本專案在 `https://tos-ai.app/mcp` 營運多租戶遠端 MCP 服務，資料每週自動更新，個人筆記與用量依帳號隔離。

| 項目 | 位址 |
|---|---|
| 介紹頁 | <https://tos-ai.app/> |
| 帳號中心 | <https://tos-ai.app/account> |
| 登入／註冊 | <https://tos-ai.app/login>、<https://tos-ai.app/account/register> |
| MCP 端點 | `POST https://tos-ai.app/mcp`（Streamable HTTP） |
| 健康檢查 | <https://tos-ai.app/healthz> |

### 快速開始

1. **建立帳號**：`/account/register` **免邀請碼**（自架可用 `TOS_INVITE_ONLY=1` 恢復邀請制）。有設定 Discord 時，登入頁的「以 Discord 登入」會直接完成登入：開放註冊模式下，首次使用者在同一趟 OAuth 流程自動建立帳號（不需要先按註冊）；邀請制則導回註冊頁填邀請碼。帳號密碼收在「其他方式」。登入支援 **Passkey（WebAuthn 無密碼）**、Discord 與密碼（Argon2id）；註冊完成會拿到 **8 組一次性 12 字元恢復碼**（僅顯示一次，請立即保存）。密碼註冊與 Discord 首次自動建帳各自有 3 次/小時/IP 限流（互不影響既有帳號登入）。
2. **建立 API Token**：登入帳號中心 →「Token」→ 建立具名 Bearer Token（`tos_…`），效期可選 30／90／365 天或永久。明碼只顯示一次，伺服器僅存 SHA-256 雜湊與顯示用前綴（前 12 字元，如 `tos_xxxxxxxx`）。
3. **設定 MCP Client**：任選下方一種，把 `YOUR_TOKEN` 換成剛才的明碼；帳號中心的「Client 設定」區塊提供五種 client 的設定範本（把 `YOUR_TOKEN` 換成剛建立的明碼，或設定 `TOS_MCP_TOKEN` 環境變數）；建立 Token 後的成功頁也會直接以你的 token 產生可一鍵複製的 Claude Code／Antigravity 指令。

```bash
# Claude Code
claude mcp add --transport http tos-copilot https://tos-ai.app/mcp -H "Authorization: Bearer YOUR_TOKEN"
```

```toml
# Codex CLI（~/.codex/config.toml；先設定環境變數 TOS_MCP_TOKEN）
[mcp_servers.tos-copilot]
url = "https://tos-ai.app/mcp"
bearer_token_env_var = "TOS_MCP_TOKEN"
```

```json
// Cursor（.cursor/mcp.json）
{"mcpServers":{"tos-copilot":{"url":"https://tos-ai.app/mcp","headers":{"Authorization":"Bearer ${env:TOS_MCP_TOKEN}"}}}}
```

```bash
# Antigravity
agy mcp add --type http -H "Authorization: Bearer YOUR_TOKEN" tos-copilot https://tos-ai.app/mcp
```

```json
// oh-my-pi（omp；原生 Pi 不含 MCP client）
{"mcpServers":{"tos-copilot":{"type":"http","url":"https://tos-ai.app/mcp","headers":{"Authorization":"Bearer ${TOS_MCP_TOKEN}"}}}}
```

### 遠端可用工具（一般使用者 19 個；管理員 24 個）

| 工具 | 主要參數 | 用途 |
|---|---|---|
| `tos_search` | `query`、`kind`、`attr`、`race`、`min_star`、`max_cost`、`limit` | 全文檢索卡片／技能／關卡 |
| `tos_get_card` | `card` | 卡片完整資料（三圍、技能、功能標籤、隊伍技、相關筆記） |
| `tos_get_skill` | `skill`、`kind` | 技能／敵技完整資料與持有卡片 |
| `tos_get_stage` | `stage` | 關卡詳情與逐波敵人（含回合 `round`） |
| `tos_list_stages` | `category`、`since`、`limit` | 關卡列表 |
| `tos_enemy_skills` | `query`、`family`、`limit` | 敵技檢索與家族成員 |
| `tos_counters` | `enemy`、`limit` | 解盾對照（硬解標籤＋軟解策略） |
| `tos_find_cards_by_tag` | `tag`、`limit` | 依功能標籤找卡 |
| `tos_render_image` | `kind`、`key`、`force`、`png` | 卡片／敵技／關卡攻略圖卡（預設回 PNG，`png:false` 取 SVG） |
| `tos_extreme_rank` | `stage`、`global`、`card`、`limit` | 極限通關隊長／成員排行 |
| `tos_forum_search` | `query`、`type`、`limit` | 巴哈社群文章檢索（含回文；角色名自動展開為卡片編號） |
| `tos_forum_get` | `thread`、`max_chars`、`max_reply_chars` | 討論串第一樓全文＋已收錄回文（`reply_posts`） |
| `tos_terms` | `query`、`category`、`limit` | 社群術語表 |
| `tos_team_skill` | `card`、`query`、`limit` | 隊伍技原文與發動條件 |
| `tos_remember` | `text`、`kind`、`key`、`source`、`status`、`ref`、`id` | 寫入個人筆記（管理員可 `shared=true` 發布到共用層） |
| `tos_recall` | `query`、`kind`、`limit` | 檢索個人筆記與共用知識層 |
| `tos_checkup_profile` | `uid`（hosted 忽略，固定綁定 UID）、`limit` | 已綁定健檢者的背包快照（暱稱、卡片數、滿等張數、卡片清單） |
| `tos_checkup_rank` | `stage`、`uid`（同上）、`top` | 以已綁定背包做個人化極限通關組隊排行（可組出／缺卡最少） |
| `tos_checkup_popular` | `action`、`leader_id`、`floor_id`、`limit` | 健檢中心全體統計（常見隊長／隊員／建議隊伍；免綁定） |

管理員另有 5 個工具：`tos_extreme_refresh`（即時刷新極限通關彙整）、`tos_forum_refresh`（即時抓取社群文章；`thread` 可只刷新單一串並抓全部回文）、`tos_db_stats`（資料量與新鮮度）、`tos_note_promote`／`tos_note_demote`（共用知識層管理）。

健檢工具（`tos_checkup_profile`／`tos_checkup_rank`）需先在帳號中心 [`/account/checkup`](https://tos-ai.app/account/checkup) 以 UID＋遊戲內活動驗證碼綁定（驗證碼只用一次、不落地、不寫日誌；token 以 AES-256-GCM 密文保存），且只能查自己的背包；未綁定時工具會回引導訊息。`tos_checkup_popular`（全體統計）免綁定。`/account/checkup/analysis` 另提供確定性「組隊分析」頁（逐波敵技、解盾對策、背包可出隊伍、巴哈 GP 前 5 劇本、可複製提示詞），內部查詢不計 MCP 每日配額。

圖卡渲染本機與遠端都提供：`tos_render_image` 在伺服器以 `rsvg-convert`（備援 Inkscape／無頭瀏覽器）把 SVG 轉成 PNG，中文字型用 Noto Sans CJK；預設直接回 PNG（聊天與下載都方便），`png:false` 才取 SVG。

多租戶隔離：私人筆記（`tos_remember`／`tos_recall`）依帳號完全隔離；共用知識層全體可讀，一般使用者只能「投稿」、由管理員在 `/admin/notes` 採納後才進共用層（管理員也可用 `shared=true` 或 `tos_note_promote` 直接發布）。

### 配額與限制

| 項目 | 限制 |
|---|---|
| 每人每日呼叫 | 3,000 次 |
| 每 IP 每日呼叫 | 5,000 次 |
| 每人速率 | 2 rps（burst 20） |
| 未認證 `/mcp` | 30 次／分鐘／IP |
| 請求大小 | 1 MiB；JSON-RPC batch 一律拒絕 |
| 工具執行 | 90 秒上限；client 帶 `Accept: text/event-stream` 時，超過 2 秒自動升級 SSE（每 15 秒送 `: ping` 心跳），否則等工具完成後以 `application/json` 單一回覆 |
| 工具輸出 | 超過 64 KiB 自動結構化截斷（仍是合法 JSON，附 `truncated`／`original_bytes`） |

超限回 `429` 並附 `Retry-After`（速率限流 1 秒、未認證 60 秒、每日配額 3600 秒）。

### 協定細節

- **傳輸**：stateless Streamable HTTP——每個 `POST /mcp` 都是獨立請求，不靠 session；`initialize`、`tools/list`、`tools/call` 可分次送出。`GET`／`DELETE /mcp` 一律 `405`（不提供 server-initiated SSE 串流與 session 刪除），JSON-RPC batch 一律 `400`。
- **版本**：`initialize` 原值回覆 `2025-06-18` 與 `2025-11-25`（預設 `2025-11-25`）；modern `server/discover` 回 `-32601`，官方 client 會自動 fallback。
- **認證**：`Authorization: Bearer tos_…`；缺少、無效或已撤銷（帳號停用會自動撤銷全部 token）回 `401`＋`WWW-Authenticate: Bearer realm="tos-ai"`；僅 token 仍有效但帳號狀態非 active 時回 `403`。
- **健康檢查**：`GET /healthz` → `{"ok":true,"version":"0.4.0"}`。
- **短效 token 交換（給同網域前端服務）**：`GET /api/session` 以伺服器端轉送的 `tos_sess` cookie 換取短效 MCP token，回 `{"user_id","username","role","mcp_token","mcp_token_expires_at"}`；未登入或 session 失效回 `401` JSON。短效 token **最長** 15 分鐘（到期對齊 UTC 的 :00／:15／:30／:45，實際期限以 `mcp_token_expires_at` 為準，請勿自行假設自取得起算 15 分鐘）、同一時間窗內重複呼叫會拿到同一顆；每次 `POST /mcp` 驗證都會回查 session，因此登出、改密碼、停用或刪帳後立即失效，成功換發會寫入使用者日誌（`token:session`）。僅供服務後端呼叫（cookie 為 `SameSite=Lax`、回應不帶 CORS 標頭）；子網域（如 `chat.tos-ai.app`）共用登入需在伺服器設 `TOS_COOKIE_DOMAIN=.tos-ai.app`。⚠️ Domain cookie 會讓 **所有** `*.tos-ai.app` 子網域的伺服器端都收得到帳號主憑證，只在全部子網域皆受信任時啟用，並避免保留無人管理的子網域。

```bash
# 以 curl 直接呼叫：列出工具
curl -s https://tos-ai.app/mcp \
  -H "Authorization: Bearer $TOS_MCP_TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}'

# 呼叫工具：查關卡（回應含逐波回合 round）
curl -s https://tos-ai.app/mcp \
  -H "Authorization: Bearer $TOS_MCP_TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"tos_get_stage","arguments":{"stage":"立志登塔"}}}'
```

### 帳號安全、日誌與隱私

- **登入方式**：Passkey（WebAuthn，可登錄多把）、Discord OAuth（可綁定／解除）、帳號密碼（Argon2id）；恢復碼可重設密碼並撤銷所有 token 與 session；改密碼會撤銷其他裝置的 session。
- **工作階段與 Passkey**：`/account/sessions` 列出作用中登入（裝置解析、來源 IP、建立／最後活動時間、目前裝置徽章），可逐筆撤銷或「登出其他所有裝置」；同頁管理 Passkey。`/account/recovery` 顯示恢復碼剩餘組數、重新產生、複製全部與下載 `.txt`。
- **Token 管理**：`/account/tokens` 建立（30／90／365 天或永久）、重新命名、撤銷，並顯示建立與最後使用時間。
- **我的筆記**：`/account/notes` 檢視／搜尋／分類篩選／刪除 MCP 私人筆記（寫入只走 MCP；每人上限 2,000 則／8 MiB）；可把筆記「投稿共用」，經管理員於 `/admin/notes` 採納後成為共享知識（可還原）；管理員另有直接發布／還原。
- **使用日誌**：`/account/logs` 顯示近 30 日每日呼叫量、熱門工具 Top 5、成功率與平均延遲，以及登入、Passkey、Token、Discord、MCP 呼叫的活動日誌（顯示**來源 IP**、狀態與延遲；User-Agent 會寫入日誌資料並包含在匯出檔；保留近 30 天、每日自動修剪）。MCP 日誌只記工具名與參數摘要（白名單欄位），不記錄筆記內容。
- **健檢中心**：`/account/checkup` 以 UID＋活動驗證碼綁定（覆蓋舊 token）；背包快照超過 12 小時會在開頁或呼叫工具時隨選更新，失效只標記不阻塞；同頁提供背包摘要。`/account/checkup/analysis` 為組隊分析分頁。解除綁定或刪帳會刪除加密 token，最後一個綁定移除時一併刪除該 UID 快照；匯出檔只含 UID 與時戳，管理員只看得到「已綁定＋最後同步時間」。
- **管理員**：`/account/admin` 提供全站使用者摘要（今日呼叫、筆記數、有效 Token／Passkey、最後 IP、健檢綁定狀態）與可依使用者／類型篩選的稽核日誌；可停用／啟用帳號（需輸入使用者名稱確認）與撤銷某人全部 Token，操作寫入日誌。
- **資料可攜與刪除**：`/account/export` 匯出 JSON（含日誌；健檢僅 UID 與時戳）；`/account/delete` 永久刪除帳號、筆記、Token、Passkey、日誌、用量紀錄與健檢綁定。

### 遠端版 vs 本機版工具差異

| 模式 | 工具數 | 包含範圍 | 差異說明 |
|---|---|---|---|
| **託管遠端 MCP**（`tos-tool serve`） | 19 個（管理員 24 個） | 圖鑑／關卡／敵技／解盾／隊伍技／極限通關／論壇與術語／圖卡渲染／個人與共用筆記／健檢（需綁定） | 圖卡在伺服器端轉 PNG；健檢 profile／rank 需帳號中心綁定且僅限本人；極限／論壇即時刷新與共用筆記採納僅管理員可用；一般使用者投稿共用層經管理員審核 |
| **本機 stdio／CLI**（`tos-tool mcp`） | 22 個 | 全部檢索與記憶＋`tos_render_image`（SVG/PNG）、`tos_extreme_refresh`、`tos_forum_refresh`、`tos_checkup_*`、`tos_db_stats` | 資料與健檢 token 全留本機，可離線查卡與產出圖卡 |

### 目錄結構

```
cmd/scraper/          維基爬蟲與資料庫匯入（全量 / 增量）
cmd/tos-tool/         主程式（CLI、stdio MCP、多租戶 HTTP MCP `serve`、管理 `admin` 與排程 `cron`）
cmd/tos-seed/         v10→v11+ 資料庫安全淨化種子工具（排除 checkup／租戶私密表）
internal/auth/        Argon2id 密碼、API token、session、邀請碼、恢復碼與 WebAuthn Passkey
internal/secure/      機密加密與金鑰派生（AES-256-GCM 健檢 token、短效 session token 的 HMAC 金鑰）
internal/db/          SQLite schema、upsert、查詢、別名、維護與使用日誌
internal/httpapi/     Streamable HTTP `/mcp`、帳號中心網頁、Discord OAuth、Passkey 與限流
internal/parser/      CJK 斷詞（FTS5）、技能文字正規化、功能標籤規則、敵技家族登錄表
internal/refresh/     資料刷新（維基 → 官方 gameAsset → 隊伍技 → 論壇）、每日官方更新與 Canary 檢查
internal/render/      攻略圖卡 SVG 渲染與 manifest 版本控制
internal/extreme/     巴哈「通關隊長彙整」與 Google 試算表匯入（極限通關隊伍）
internal/forum/       巴哈神魔板社群文章爬取（手機版列表／搜尋／文章解析）與匯入
internal/teamskill/   tos-tools 隊伍技純 Go 下載、解析與匯入
internal/checkup/     神魔健檢中心 API（背包、常用隊長、建議組合）
internal/version/     版本常數
internal/wiki/        MediaWiki API client、wikitext 與實體解析
skills/tos-strategy/  SKILL.md（攻略思考框架、解盾對照表、自我驗證規則）
                      references/mechanics.md（進階機制與術語，按需讀取）
                      references/community.md（巴哈社群術語與玩法整理，按需讀取）
                      references/community-terms.json（術語表資料，供 forum seed-terms 匯入）
                      references/cases.md（真實通關個案與隊伍判讀示範，按需讀取）
                      references/time-cards.md（時光牌／流光系統、效果與應用，按需讀取）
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
bin/tos-tool image card 莫莉 --png             # 同時輸出 PNG（自動用本機瀏覽器或 rsvg-convert 轉檔）
bin/tos-tool image enemy 拼圖盾                # 敵技圖卡（效果／解盾對策／標籤）
bin/tos-tool image stage 誓言的重量             # 關卡圖卡（逐波敵人＋敵技＋限制／成就／獎勵）
bin/tos-tool image check                       # 檢查已生成圖卡是否過期
bin/tos-tool extreme import                    # 匯入巴哈「通關隊長彙整」與 Google 試算表（首次約數十分鐘）
bin/tos-tool extreme reimport                  # 以既有資料重算關卡對位（不重抓巴哈；--sheet 只跑一張表）
bin/tos-tool extreme rank --stage 為歌姬獻上喝采  # 極限通關隊長／成員排行（--global、--card N）
bin/tos-tool forum crawl --keywords "術語,新手,組隊,轉珠,龍刻" --latest-pages 10  # 爬取巴哈社群文章
bin/tos-tool forum search 界王拳              # 檢索社群文章（標題、內文摘要；--type 攻略）
bin/tos-tool forum thread 697991              # 單篇討論串（第一樓＋已收錄回文；--fetch 即時抓取含全部回文）
bin/tos-tool forum backfill                   # 為已收錄的彙整串補抓回文（--filter、--limit、--max-pages）
bin/tos-tool forum list --type 攻略           # 已收錄文章清單
bin/tos-tool forum stats                      # 社群語料統計（篇數、字數、回文數、類型分布）
bin/tos-tool forum seed-terms --file terms.json  # 匯入社群術語表
bin/tos-tool forum export --out data/forum-export # 匯出語料 Markdown 批次
bin/tos-tool term 空轉                        # 查詢社群術語表（--category 轉珠）
bin/tos-tool checkup login --uid <UID>         # 健檢中心登入（遊戲內活動驗證碼由 stdin 讀取）
bin/tos-tool checkup import                    # 匯入自己的背包（--uid 可看他人公開資料）
bin/tos-tool checkup rank --stage 黑暗吞噬的長夜  # 我的背包能組出哪些極限通關隊伍、還缺哪幾張
bin/tos-tool checkup popular leaders           # 全體玩家常用隊長排行
```

所有子命令支援 `--json`（適合程式或 LLM 消費；`forum search --json` 輸出 `{count, hits, expanded_card_ids?}` 物件、`forum backfill --json` 另含 `partial`／`aborted` 欄位）。資料庫路徑：`--db` > 環境變數 `TOS_DB` > `data/tos.db`。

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

輸出為**確定性 SVG**（同資料同版本 → 逐位元組相同；角色圖位元組也納入內容雜湊），預設寫到 `assets/generated/`（`--out-dir` 或 `TOS_IMG_DIR` 可改）。加 `--png` 會同時輸出同尺寸 PNG：優先使用 `rsvg-convert`／`Inkscape`，沒有時自動改用 Chrome／Chromium／Edge／Firefox 的無頭截圖（各自使用暫存設定檔，不影響正在開的瀏覽器）；PNG 版會先鋪滿深色底，圓角外不露白邊。版本控制靠同目錄的 `manifest.json`：每張圖記錄 `data_version`（schema 版本＋爬取時間戳）、內容雜湊、生成時間、檔案大小與 PNG 資訊；重跑時資料未變直接快取，`--force` 可強制重繪（卡片會重新抓角色圖），`tos-tool image check` 列出已過期（資料已更新、檔案遺失或損毀）的圖卡。

### 極限通關彙整排行

攻略資料庫之外，`tos-tool extreme` 會匯入社群實際的**極限通關隊伍**：

- **來源**：巴哈姆特神魔板（`bsn=23805`）的「通關隊長彙整」系列。以手機版 AJAX 枚舉搜尋結果，抓第一樓的 Google 試算表；同一本試算表常給多個關卡共用，每關卡一個分頁。
- **解析**：主分頁逐列取樓層、隊長、隊員、戰友、卡數、時光牌數（試算表 N 欄）、隊伍類型、屬性／種族組成與註記；「出場統計」分頁取卡片出場次數。
- **對位**：由串標題解析關卡名、級別、年月與挑戰任務難度；分頁區段或分頁名（如「2025/12月EX.1」）優先，跨年度總表以分頁自己的年份為準。標題只有月份時以**巴哈發文時間**補年份（僅在該月一日前後 45 天內才採用）。多年月關卡（如「月月挑戰之夜長月 2025/6~10」）在 `open_record` 缺漏時改用頁名月份範圍判斷。整年彙總統計分頁不對應單一關卡。合作活動總表常見「日期＋頭目」分頁，會用波次敵人反查關卡，**只在結果唯一時採用**，不確定就留未對位（`stage_id=0`）。
- **重算對位**：`extreme reimport` 不重抓巴哈，只用資料庫既有的討論串標題與工作表重跑上述對位（`--sheet` 可只跑一張表），適合在對位邏輯更新後修正既有資料。
- **排行**：`extreme rank --stage <關卡>` 給隊長、成員與出場統計；`--global` 依通關關卡數排隊長；`--card <編號>` 查某卡出現過的關卡。同名挑戰任務每月各是一筆關卡，可指定月份難度或直接用 `--stage <stage 編號>`。
- 後期 LV.9 多數月份已無彙整（難度偏低），月挑戰以 LV.10／Extra 為主；資料量與對位狀態見 `extreme list`。

### 巴哈社群知識（論壇文章 × 術語表）

攻略資料庫之外，`tos-tool forum` 會把巴哈神魔板（`bsn=23805`）的**社群文章**收進本機，補上「玩家怎麼講、怎麼玩」：

- **入口**：桌面版 `forum.gamer.com.tw` 與 `api.gamer.com.tw` 的看板端點都取不到完整資料；本工具走**手機版** `m.gamer.com.tw` 的 AJAX 列表與 `C.php` 文章頁（伺服器端渲染 HTML），與極限通關彙整同一條路。
- **爬取**：`forum crawl` 以關鍵字搜尋＋最新頁列表收集討論串，逐串抓第一樓（攻略、教學、整理文的知識多在一樓），預設 700ms 禮貌延遲；已收錄的串預設跳過（`--refresh` 重抓、更新 GP／回覆數與內文）。內文會轉純文字：保留段落換行，圖片以 `[圖片]` 標記、影片 `[影片]`。
- **回文**：每串第一頁（20 樓）的回文一律收錄；**標題含「彙整」的討論串逐頁抓完**（`page=N` 分頁、上限 30 頁）。通關隊長彙整的紀錄在回文裡、以卡片編號記載（例如「11201/54/1 排行」），`forum backfill` 可為既有彙整串補抓、`forum thread <id> --fetch` 即時抓單一串（含全部回文）。分頁中遇到維護頁、站方忽略 `page` 參數（回傳重複樓層）或解析不到回文時，該串標記為**部分抓取**：只更新、不刪除既有回文，`tos_forum_refresh` 與 `forum backfill` 會回報 `replies_partial`／`partial`。`tos_forum_get` 單串最多回傳 1000 則回文（`max_reply_chars` 控制總字數）。
- **入庫**：`forum_threads`（標題、類型、子板、作者、時間、GP、回覆數、內文）＋ `forum_replies`（樓層、作者、時間、內文）＋ FTS5（與維基同一套 CJK 斷詞；每串一份文件＝標題＋第一樓＋回文）；`forum search` 先 AND 後 OR、再退 LIKE，命中在回文時附 `reply_floor`／`reply_snippet`，角色名會自動展開為卡片編號再檢索（`expanded_card_ids`）。
- **術語表**：`community_terms` 由論壇文章整理出的黑話、簡稱、玩法與隊伍類型用語（詞義、分類、別名、出處）；`forum seed-terms --file <json>` 全量匯入，`term <關鍵字>` 查詢。
- **給 Agent**：MCP 工具 `tos_forum_search`（文章檢索，回傳摘要片段；含回文命中與角色名展開）、`tos_forum_get`（第一樓全文＋`reply_posts` 回文，可截斷）、`tos_forum_refresh`（即時抓取，同步、可取消；`thread=<編號>` 抓單一串含全部回文）、`tos_terms`（術語表）。
- **新舊內容**：語料同時涵蓋 2013 年創板初期與 2026 年現行版本；整理檔（`skills/tos-strategy/references/community.md`）以近年發文與現行版本為準，過時術語會標注「歷史」。社群文章是玩家觀點：機制與數值仍以維基資料庫為準，引用時附上原串。

### 隊伍技（team_skills）

維基卡片模板沒有隊伍技（`skills.kind` 只有 active／leader／combo／enemy），本專案改由社群資料補上：

- **來源**：tos-tools（蒼曜，<https://github.com/tinghan33704/tos-tools>）的 `monsterData.tsx`，社群維護、每日更新；含每張卡的隊伍技原文（`description`）、發動條件（`activate`）、效果標籤與關聯卡號。最終仍以遊戲內文字為準。
- **抓取與匯入**：`tos-tool team-skill fetch` 下載、轉出 `data/tos-tools/team_skills.json`（約 2,300 張卡、4,900 條）並匯入（全量替換 `team_skills` 表）。抓取與轉檔是純 Go（小型掃描器把 TSX 資料字面量轉 JSON，不執行任何程式碼），不需要 Node；`team-skill fetch --import=false` 只寫檔，`team-skill import --file` 可匯入既有檔案。
- **查詢**：`team-skill <卡片>`（編號／名稱／別名）列出該卡全部隊伍技與發動條件；`team-skill --query <關鍵字>` 檢索描述、條件、卡名與效果標籤（如「無視拼圖盾」「轉化」；玩家統稱與官方名稱不同時兩邊都搜得到）。`tos_get_card` 的輸出也會自動附帶 `team_skills`。
- **用途**：組隊時先確認哪些盾由隊伍技內建解決（如司波深雪的塗珠＋無視盾、曼陀羅的共享流光連動），再配解盾卡，避免重複配置。
- **版本**：資料含社群標注的版本（如 `v2024.40`）；關鍵字檢索的相同技能內容會合併成一筆（進化鏈各型態共用原文），代表卡取現行版本、其他卡片列 `also_on`。

### Agent 筆記（MCP 自學習）

MCP 端的外部記憶：Agent 把學到的遊戲知識寫進本機 `agent_notes`，之後任何 session（或其他 MCP client）都能召回，不必塞進 harness 的記憶檔。

- **`tos_remember`**：寫入筆記（`kind` 分類：術語／機制／隊伍／關卡／更正／其他；`key` 為卡號／卡名／關卡／術語；`source` 出處）。使用者親自確認的事實設 `status=confirmed`，來源會自動標「使用者確認 YYYY-MM-DD」；其餘為 `unverified`。同 `kind+key+text` 去重更新，帶 `id` 可改既有筆記。
- **`tos_recall`**：關鍵字檢索，`confirmed` 優先、再依被召回次數排序；每次召回累計 `hits`。
- **自動附掛**：`tos_get_card` 會附上與該卡相關的筆記（`key` 為卡號／卡名，或 `ref` 含卡號）。
- **配額**：每人 2,000 則、單則 4,000 字元、總量 8 MiB（私人筆記；共享層另計）。
- **共用知識層（集大家之成）**：使用者在 `/account/notes` 把私人筆記「投稿共用」→ 管理員於 `/admin/notes` 採納／退回；採納後進共享層（原擁有者記錄為 `origin_user_id`，可還原）。共享層全體可讀，寫入僅經審核流程。
- **邊界**：MCP 不會改變模型權重——這是「外部記憶＋檢索」式的學習；筆記是累積知識、非官方資料，與遊戲內文字衝突時以遊戲為準。行為偏好（怎麼工作）留在 harness 記憶，遊戲事實走這裡。


### 健檢中心（個人背包 × 建議隊伍）

`tos-tool checkup` 串接官方健檢中心（<https://checkup.tosgame.com>）的後端 API，全部以標準庫實作：

- **登入**：`checkup login --uid <UID>`，輸入遊戲內「設定 → 其他 → 遊戲公告」左上角的**活動驗證碼**。驗證碼只在遊戲內顯示、有有效期，本工具只從 stdin 或環境變數 `TOS_CHECKUP_AUTH` 讀取，不落地也不進 shell history；換得的 token 存於使用者設定目錄（Windows `%AppData%\tos-auto\checkup.json`，Unix 權限 0600，`TOS_CONFIG_DIR` 可改），不寫入資料庫。
- **匯入**：`checkup import` 抓取背包（卡片編號、等級、技能等級、昇華等級），每份副本逐份保存（同一張卡多張副本不再去重），存入本機 SQLite；介面同時顯示「N 張 · M 種」。`--uid` 可匯入他人的公開資料。
- **個人化排行**：`checkup rank --stage <關卡>` 把背包與極限通關隊伍比對；投稿列出的隊長與隊員需自備、**戰友可借用**，列出可組出的隊長／隊伍與缺卡最少的隊長。彙整表常只列關鍵卡片（少數投稿才列滿 4 名隊員），因此「可組出」是指**投稿列出的卡片都持有**，不代表已驗證完整 6 人隊；輸出會標示投稿張數、時光牌數與「部分名單」。因為本機只有卡片的滿等等級，標示為「滿等」；技能與昇華等級原樣呈現，不硬猜官方 All Max。
- **全體統計**：`checkup popular leaders`（常用隊長）、`members --leader N`（常見隊員組合）、`floors`（建議關卡）、`teams --floor N`（建議隊伍）。這四個端點免登入即可查；排行 API 的 `count` 欄位是**名次**（1＝最常用、同分同名次），不是使用次數。
- **隱私**：登入狀態與背包只留在本機；`checkup logout` 刪除 token，`checkup status` 看目前狀態。資料表為 `checkup_players`／`checkup_cards`（每種卡）／`checkup_card_copies`（每份副本）。
- **加好友**：作者遊戲 UID [`347037565`](https://checkup.tosgame.com/case/347037565)（公開健檢頁面）。神魔之塔好友邀請請註明「來自 GitHub」；驗證碼不在 repo、也不公開。



## MCP 設定（給 Agent 使用）

`tos-tool mcp` 以 stdio 提供 22 個工具：`tos_search`、`tos_get_card`（含隊伍技與相關筆記）、`tos_get_skill`、`tos_get_stage`、`tos_list_stages`、`tos_enemy_skills`、`tos_counters`、`tos_find_cards_by_tag`、`tos_db_stats`、`tos_render_image`（卡片／敵技／關卡圖卡；預設轉 PNG 並附圖檔本體、`png:false` 取 SVG；`image_error`／`png_error` 說明未附圖原因；輸出目錄讀 `TOS_IMG_DIR`）、`tos_extreme_rank`（極限通關排行）、`tos_extreme_refresh`（即時抓取彙整串與試算表，`thread` 可只刷新單一串；呼叫期間其他工具仍可用、可取消，同時間僅允許一個刷新；keyword 模式可能數分鐘）、`tos_forum_search`（社群文章檢索，`type` 可篩文章類型；角色名自動展開為卡片編號）、`tos_forum_get`（討論串第一樓＋已收錄回文 `reply_posts`）、`tos_forum_refresh`（即時抓取板上文章，同步、可取消；`thread` 抓單一串含全部回文）、`tos_terms`（社群術語表：黑話／簡稱／玩法與隊伍類型用語）、`tos_team_skill`（隊伍技原文與發動條件；檢索會合併同內容技能並列 `also_on`）、`tos_remember`（寫入 Agent 筆記）、`tos_recall`（檢索 Agent 筆記）、`tos_checkup_profile`（背包快照）、`tos_checkup_rank`（背包 × 極限通關隊伍）、`tos_checkup_popular`（常用隊長／建議組合）。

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
`references/community.md` 整理巴哈神魔板的黑話術語、技巧與玩法類型（標注現行／歷史）；`references/cases.md` 收錄真實通關個案（含「隊長及戰友均為…」閘門誤判、2 卡最低隊形、逐波解法與信心標記），示範資料庫與遊戲內文字的分工；`references/time-cards.md` 說明時光牌（流光）的取得、插牌規則（一隊 1 張）、FP 資源、效果類型與應用（依巴哈語料＋玩家確認，未覆蓋處標待驗證）。

安裝到 Claude Code（專案層）：

```bash
mkdir -p .claude/skills
cp -r skills/tos-strategy .claude/skills/
```

## 自行架設遠端 HTTP MCP 服務（`tos-tool serve`）

若需自架多租戶 HTTP MCP 伺服器，可直接使用內建子命令（建議搭配 TLS 反向代理如 Caddy 與 `127.0.0.1` loopback 綁定）：

```bash
# 1. 若來自單機版資料庫，先用 tos-seed 複製純遊戲／論壇表（排除個人健檢與舊租戶表）
go build -o bin/tos-seed ./cmd/tos-seed
bin/tos-seed --from data/tos.db --to /var/lib/tos-ai/tos.db
# 目標的論壇資料較新時（例如遠端持續爬取）改用 --skip-forum：保留目標的
# forum_threads／forum_replies／community_terms 與其 FTS 文件，只換其餘內容表
bin/tos-seed --from data/tos.db --to /var/lib/tos-ai/tos.db --skip-forum

# 2. 初始化第一位管理員並接手既有筆記（密碼由 stdin 讀取）
printf 'YourStrongAdminPassword\n' | bin/tos-tool admin bootstrap --username admin --email admin@example.com --db /var/lib/tos-ai/tos.db

# 3. 啟動 HTTP 服務（serve 只負責 HTTP；資料更新另跑 cron）
#    預設開放註冊；若要邀請制，設 TOS_INVITE_ONLY=1 並建立邀請碼：
#    bin/tos-tool admin invite create --uses 5 --expires 168h --db /var/lib/tos-ai/tos.db
TOS_STATE_KEY="$(openssl rand -hex 32)" TOS_IP_HASH_KEY="$(openssl rand -hex 32)" \
  bin/tos-tool serve --addr 127.0.0.1:18080 --base-url https://your-domain.example --db /var/lib/tos-ai/tos.db

# 4. 另開一個長駐程序跑每週刷新、每日官方更新與每日 canary（可交給 systemd／tmux 管理）
bin/tos-tool cron --db /var/lib/tos-ai/tos.db
```

可選環境變數：`TOS_DISCORD_CLIENT_ID`／`TOS_DISCORD_CLIENT_SECRET`（Discord OAuth，預設回呼 `BaseURL/login`）、`TOS_DISCORD_REDIRECT_URI`、`TOS_DISCORD_GUILD_ID`（設定後只允許該 Discord 公會的新使用者建立帳號，含密碼註冊與登入頁的 Discord 首次自動建帳；需要 guilds scope，結果快取 10 分鐘；既有帳號登入一律不受影響）、`TOS_INVITE_ONLY`（1/true＝註冊需邀請碼）、`TOS_COOKIE_DOMAIN`（例 `.example.com`，讓子網域共用登入 cookie；預設 host-only；啟用前請評估下方「短效 token 交換」的安全性權衡）、`TOS_MCP_USER_RPS`／`TOS_MCP_USER_BURST`／`TOS_MCP_USER_DAILY`／`TOS_MCP_IP_RPS`／`TOS_MCP_IP_BURST`／`TOS_MCP_IP_DAILY`／`TOS_MCP_UNAUTH_PER_MIN`（覆寫 `/mcp` 預設限流與配額；同機 loopback 呼叫不計 IP 桶）、`TOS_TRUSTED_IPS`（逗號分隔的受信任服務來源 IP，例如遠端 chat 後端；這些來源不計 per-IP 限流與每日配額桶，但仍受每人限流、配額與 token 驗證約束；loopback 一律受信任）、`TOS_DISCORD_WEBHOOK`（供 `tos-tool cron` 每週刷新／每日 canary 失敗告警）。

**啟用 Discord 公會把關**：在 Discord 開啟「使用者設定 → 進階 → 開發者模式」，對目標伺服器右鍵「複製伺服器 ID」，把 64 位元字串寫入伺服器環境變數 `TOS_DISCORD_GUILD_ID` 後重啟 `tos-mcpd`。留空＝不檢查公會（目前預設）；設定後只擋「新帳號建立」（密碼註冊與登入頁的 Discord 首次自動建帳），既有帳號登入不受影響。公會查詢暫時失敗時，既有帳號仍可登入，但不會自動建立新帳號。

健檢 token 以 AES-256-GCM 加密保存，金鑰由 `TOS_STATE_KEY` 派生；**更換 `TOS_STATE_KEY` 會使既有健檢綁定失效**（使用者需重新輸入驗證碼），其餘資料不受影響。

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
- 第二來源：**官方客戶端 gameAsset 資料表**（`cf.tosconfig.com`，經 loginConfigs／gameAsset 索引取得，base64＋ChaCha20 解密）。作為官方數值的交叉驗證來源，只在使用者本機資料庫與 `data/` 保存，**不隨 repo 散布、不進 `tos-seed`**；重製或再散布前請自行確認官方服務條款。金鑰內建於程式並可用 `TOS_OFFICIAL_ASSET_KEY` 覆寫（不會寫入 DB 或日誌，只記指紋）。
- 極限通關隊伍來源：**巴哈姆特神魔之塔板「通關隊長彙整」系列**與其連結的 Google 試算表（各串作者整理）。本專案只在使用者本機抓取與檢索，不重新散布試算表內容；引用時請尊重原作者並附上原串。
- 社群文章來源：**巴哈姆特神魔之塔哈啦板**（`bsn=23805`）公開文章第一樓，以手機版頁面抓取並遵守禮貌延遲。內容為各原作者觀點（非官方）；本專案只在使用者本機儲存與檢索，不重新散布全文，引用時請附上原作者與原串連結。`community_terms` 為自語料整理出的衍生資料，出處欄標注來源討論串。
- 健檢中心資料：<https://checkup.tosgame.com>（官方）。API 為非公開介面，可能隨網站改版失效；登入 token 與背包只存在使用者本機（token 於設定目錄、背包於 `data/tos.db`），`checkup logout` 可刪除 token。活動驗證碼不保存。
- 隊伍技資料來源：**tos-tools**（蒼曜，<https://github.com/tinghan33704/tos-tools>）的 `monsterData.tsx`，社群整理、每日更新；`tos-tool team-skill fetch` 只取隊伍技欄位轉存本機（純 Go、免 Node），最終以遊戲內文字為準。
- 時光牌官方數值摘要：**tos-info.app**（<https://tos-info.app/gallery>）的 chronon 圖鑑資料（版本見 `references/time-cards.md` 附錄）。
- 名詞與功能標籤體系參考社群工具 [`tinghan33704/tos_tools`](https://github.com/tinghan33704/tos_tools) 的公開詞彙。
- 本專案程式碼授權：**MIT**（見 [`LICENSE`](LICENSE)）。維基資料的 CC BY-SA 條款不受此授權取代，重製資料時仍須遵守維基授權。
- `data/tos.db` 為建置產物，不隨 repo 散布。

### 官方 gameAsset 第二來源

每日 cron 會在維基之後嘗試更新官方資料；首次使用可先手動抓一次：

```bash
bin/tos-tool official fetch --import          # 抓取＋匯入（版本化 URL，預設 2026.701）
bin/tos-tool official status                  # 狀態統計（ok/empty/excluded/missing）、新鮮度、失敗表、最近比對
bin/tos-tool official list                    # 逐表狀態（索引列數 vs 實際列數、空表、排除表）
bin/tos-tool official show monsters 1         # 檢視原始列（--fields a,b、--raw、--id、--offset、--json）
bin/tos-tool official diff                    # 立即比對官方 vs wiki（--run N、--history、--summary）
bin/tos-tool official fetch --import=false --out data/official --force   # 離線快照
bin/tos-tool official fetch --source data/official --import              # 由快照匯入
```

資料完整性與可見性：

- 索引中的 225 張表全部有紀錄：`ok`（已入庫）、`empty`（索引 rows=0，約 74 張未啟用的活動／條件式表）、`excluded`（預設不下載的 `patchInfo@ios`）、`missing`（上次有、本次索引已消失，保留舊資料並標記）與 `failed`。`official status` 會印出各狀態數量與索引表數，不再只顯示「有抓到幾張」。
- 下載後強制重算索引 checksum（實測為下載原文的 CRC32）並比對，不符即該表失敗（必要表則整輪失敗），不再只印警告。
- 索引宣告 0 列的表會清掉舊資料（活動結束不再留下過期內容）；表格從索引消失時保留資料但標記 `missing`；`patchInfo@ios` 以 `excluded` 顯示索引列數。
- 快照 manifest 會保留上述狀態，離線匯入也能重現空表／排除表。
- 差異比對：卡片數值、進化邊、進化素材與主動技 CD 不一致記為 error；wiki 端明顯占位（數值 0、CD 0/0、「沒有技能」）降為 info。造型卡會沿用 base 卡的官方技能，wiki 放在 `target.evo_from` 的反向進化邊也算涵蓋，分歧進化只要 wiki 對上任一 target 即不算錯誤。`official diff --summary` 可按 entity／field 聚合，歷史只保留最近 50 次。
- `official show --limit` 可到 1000 並支援 `--offset` 分頁；`official diff --entity`／`--field`／`--offset` 可篩選與分頁。

版本未設定時 `cron` 會跳過官方階段（不算錯誤、不告警）；`cron --skip-official` 可全域關閉。若 loginConfigs 回應的版本與設定不同，**不自動升級**：該輪更新會警示並沿用既有資料，需更新版本設定後再抓。換版時由新版 APK／客戶端取得 `version`／`versionKey`（必要時新的 `GameAssetKey`），設 `TOS_OFFICIAL_VERSION`／`TOS_OFFICIAL_VERSION_KEY`（或 `--official-version` 等旗標）後執行 `official fetch --import`，再以 `official status` 確認各表列數與版本。`status` 會在 `fetched_at` 超過 48 小時時提示日更 cron 可能未執行。差異明細保存在 `official_diff_*`。
