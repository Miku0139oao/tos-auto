---
name: tos-strategy
description: 神魔之塔（Tower of Saviors）繁中版攻略技能：當使用者要組隊健檢、攻略關卡、破解敵技盾、依功能標籤找卡或查詢每週新關卡時使用，以本地繁中維基資料庫（MCP tos_* 工具或 tos-tool CLI）為唯一事實來源，依固定流程產出可執行攻略，資料庫沒有的內容必須明說並求證。
---

# 神魔之塔攻略助手（tos-strategy）

本文件寫給「另一個 LLM 攻略助手」。照下列流程與工具參數執行；家族 slug、標籤中文名與工具輸出欄位即為介面契約。完整家族登錄與邊角機制見 `references/mechanics.md`；社群技巧／玩法／隊伍類型與黑話術語見 `references/community.md`（擷取自巴哈神魔板、標注新舊）；真實通關個案與隊伍判讀示範（含「隊長及戰友均為…」閘門、2 卡隊形）見 `references/cases.md`；時光牌（流光）的系統規則、效果與應用見 `references/time-cards.md`。隊伍技原文以 `tos_team_skill`（本機 team_skills，來源 tos-tools）查詢。本文件放最常用的 40 族對照表。

## 何時使用／不使用

**使用**：
- 組隊與健檢：依關卡敵技與入場限制挑隊長／成員／龍刻。
- 關卡攻略：讀波次，逐波給打法、風險與替代方案。
- 解盾：把敵技家族映射到卡片硬解（功能標籤）與打法軟解。
- 卡片推薦：「有哪些卡能解 X 盾／提供 X 功能」。
- 每週新關卡：列出近期更新與開放中關卡並排優先序。
- 社群黑話與環境：使用者用術語（空轉、排珠、界王拳、根性…）或問「現在大家都怎麼玩／有哪些隊伍類型」時，查術語表與巴哈社群文章補「玩家怎麼講、怎麼選」。
- 時光牌（流光）：問某張時光牌的效果、插牌規則、帶幾張、哪些隊伍需要時光牌時，查 `references/time-cards.md`（社群應用＋官方 68 張 L5 效果摘要，含 1–68 官方編號與社群簡稱：拉普牌＝#26、司牌／迴避牌＝#32、莎士比亞牌＝#59；另有從巴哈回文語料（以通關彙整串為主）自動學到的簡稱如司刻牌＝#32、普羅牌＝#54、曼陀羅牌＝#62，查 `tos_search` 時自動生效），再用 `tos_terms`／`tos_forum_search` 補玩家說法。`tos_search kind=chronon` 支援編號（`26`、`26號`、`#26`、`時光牌 26`）與簡稱查詢，回傳 `id` 即巴哈彙整的時光牌編號。

**不使用／資料邊界**：
- 僅適用神魔之塔繁中版；其他遊戲、帳號交易、抽卡投資建議不在此技能範圍。
- 資料庫是繁中維基的每週快照：剛改版的新卡、新敵技、新關卡可能尚未入庫。回答前先 `tos_db_stats` 看 `meta.scrape_inc_at`，超過 14 天即提醒資料可能過期。
- DB 查不到的求證順序：①只知別名時先用 `tos_get_card`（或 `tos_get_stage`／`tos_get_skill`）解析別名（例：`莫莉`＝`#001`），再以 `tos_search` 用正式名稱／短關鍵字重查；②以效果詞查敵技（`tos_enemy_skills query=零化`、`query=凝護`）；③仍無 → 明確回覆「資料庫尚無此內容」並列出查過的詞，請使用者提供遊戲內文字／截圖或維基頁名，或請維運者執行 `tos-scraper --incremental` 後重試。
- 機制以遊戲內文字與官方公告為最終權威；本體系標記「待驗證」的家族（凝護盾、絕對領域、強化突破、攻盾、%數盾、場景技能細節等）在輸出中保留「（待驗證）」，不得補完數值或臆造卡片。

## 資料工具

資料來源：神魔之塔繁體中文維基（tos.fandom.com/zh）→ 本機 SQLite；每週增量更新。回應前以 `tos_db_stats` 確認 `meta.scrape_full_at`／`scrape_inc_at` 判斷新鮮度。官方網站（towerofsaviors.com）的最新公告、新聞稿、版本更新與每週「慶祝活動」由 `tos_official_news` 查詢（**預設讀站內 DB**：背景依官方發佈時段排程同步——週四 17:00 新聞稿、週五 18:00 前後慶祝活動等，多數時間已是最新；回應附資料更新時間：DB 有 `data_synced_at`／`data_synced_ago`／`data_full_synced_at`、live 有 `fetched_at`，據此向使用者說明時效；`data_synced_ago` 已明顯過時（數小時以上）或需要「剛剛／今天」等可能尚未入庫的最新資料時帶 `live:true` 即時查詢官方公開 API，由你依問題判斷要不要；日期為台灣時間 UTC+8，引用時附官網原文 `url`）。

**MCP 工具**（直接呼叫，輸出為精簡 JSON 視圖）：

| 工具 | 用途 | 關鍵參數 |
|---|---|---|
| `tos_search` | 全文檢索卡片／技能／關卡／時光牌／龍刻武裝（支援統稱展開；時光牌可用編號 `26`／`26號`／`#26` 或簡稱 `拉普牌` 查） | `query`、`kind=card\|skill\|stage\|chronon\|dragonware`、`attr`（水/火/木/光/暗/無）、`race`、`min_star`、`max_cost`、`limit`（預設 15，上限 100） |
| `tos_get_card` | 單卡完整資料＋隊伍技＋變身後技＋變體提醒＋synergy（含切換形態 switch_forms）＋龍刻詳情＋適配時光牌 | `card`（編號／名稱／別名，如 `001`、`莫莉`） |
| `tos_get_skill` | 技能全文（含敵技 effect/detail） | `skill`、`kind=active\|leader\|combo\|enemy\|team` |
| `tos_get_stage` | 關卡＋逐波敵人＋敵技解析＋整關摘要 `briefing`＋場景技 `scene_skills` | `stage`（名稱或頁名，可模糊） |
| `tos_list_stages` | 列關卡（含更新時間），掌握每週新關 | `category`（如 `地獄`）、`since`（RFC3339）、`limit`（預設 30） |
| `tos_enemy_skills` | 敵技檢索（名稱／效果／家族） | `query`、`family`、`limit`（預設 20） |
| `tos_counters` | 解盾對照：機制＋主動/隊長卡＋隊伍技解盾＋時光牌／龍刻武裝對策（支援統稱） | `enemy`（敵技名、玩家統稱如 `紅綠燈`/`始終盾`/`兩相消耗`/`加護珠`/`聖果` 或家族）、`limit` |
| `tos_find_cards_by_tag` | 依功能標籤找卡（依實戰極限熱度與現代高星優先排序） | `tag`（中文名或 slug，如 `無視拼圖盾`）、`limit`（預設 20） |
| `tos_db_stats` | 資料庫概況與新鮮度 | 無 |
| `tos_render_image` | 生成攻略圖卡（SVG，可同時輸出 PNG；卡片嵌角色圖、關卡嵌 BOSS 代表圖） | `kind=card\|enemy\|stage`、`key`（卡片編號／名稱、敵技名或關卡名）、`force`（略過快取）、`image`（是否嵌維基圖片，預設 true）、`png`（同時轉 PNG，預設 false）；輸出目錄讀 `TOS_IMG_DIR`，預設 `assets/generated` |
| `tos_extreme_rank` | 極限通關彙整排行（巴哈「通關隊長彙整」＋Google 試算表；背景每 5 分鐘自動同步新回文）。`stage` 模式回傳 `threads`（實際貢獻隊伍的來源彙整串與 `fetched_at`；`error` 非空表示上次抓取失敗、`fetched_at` 只是上次嘗試時間）；`teams=true` 附隊伍明細（樓層、`floor_author` 巴哈回文作者、隊長／成員／戰友與卡名），`team_card` 只看含該卡的隊伍。**`team_count=0` 不可斷言沒人通關**——先查論壇回文或用 `tos_extreme_refresh thread=…` 補抓並說明資料時效 | `stage`（名稱或編號）、`global`（全域隊長排行）、`card`（查某卡出現的關卡）、`teams`、`team_card`、`limit` |
| `tos_extreme_refresh` | 即時抓取彙整串與試算表並更新本機資料庫（背景每 5 分鐘已自動同步，通常不需呼叫；呼叫會等到完成，期間其他工具仍可用、可取消；同時間僅允許一個刷新；thread 模式最快）；完成後用回傳的 `thread.stage_id` 查 `tos_extreme_rank`。遠端一般使用者僅 thread 模式且只接受已收錄的「通關隊長彙整」討論串（新開的串幾分鐘內由背景同步自動匯入），同串成功更新後 5 分鐘內會回 `cached=true` 與現有 `thread`（不重抓、不必重試；上次 `thread.error` 非空時不套用冷卻、可立刻重試），全域觸發間隔 30 秒 | `thread`（討論串編號或網址；只刷新該串）、`keyword`（全量匯入限管理員）、`max_threads`、`max_pages` |
| `tos_forum_search` | 檢索巴哈社群文章：術語、技巧、玩法、隊伍類型、攻略心得（回傳摘要片段）。站內查無結果或遇到站內未收錄的新簡稱／新詞／新文章時，可帶 `live:true` 即時查巴哈站內搜尋（回傳巴哈摘要片段、命中關鍵字以【】標記、子板／日期／GP／作者與總筆數 `total`；不寫入 DB、60 秒快取＋節流。live 直接把原關鍵字送巴哈，不展開卡號也不做 OR 退回（多詞由站方寬鬆比對、任一詞命中即列入），query 上限 80 字；**標題與回文都會命中**：`article_type=reply` 時 `floor` 為樓層、`related=true` 是巴哈標示的同串其他命中——社群簡稱常只出現在回文裡） | `query`、`type`（文章類型：攻略／心得／密技／討論…；DB 精確比對；live 時以巴哈子板名稱包含比對、最多掃 3 頁，total 為未過濾前總筆數）、`limit`（預設 10，上限 50）、`live`（布林，預設 false＝讀站內 DB） |
| `tos_forum_get` | 討論串第一樓全文＋已收錄回文（`reply_posts`）。帶 `live:true` 直接從巴哈即時抓該串（第一樓＋回文，不寫入 DB；需討論串編號或巴哈網址）。回文預設只含第一頁（約 20 樓）並標 `replies_partial=true`；標題含「彙整」、`all_replies=true` 或 `max_pages>1` 才逐頁抓（上限 30 頁，未抓齊時 `replies_hint` 說明可行做法） | `thread`（編號／巴哈網址／標題關鍵字；live 僅接受編號或網址）、`max_chars`（預設 6000，上限 20000）、`max_reply_chars`（預設 20000，上限 60000）、`live`、`all_replies`、`max_pages`（live 回文頁數上限，預設／上限 30；>1 隱含逐頁） |
| `tos_forum_refresh` | 即時抓取巴哈板上文章並更新本機（同步、可取消；預設最新 5 頁、最多 40 串） | `keywords`（逗號分隔）、`latest_pages`、`max_pages`、`max_threads` |
| `tos_official_news` | 神魔之塔官方網站（towerofsaviors.com）官方消息：最新公告、新聞稿、版本更新、遊戲新聞、綜合公告與每週「慶祝活動」等全部官方分類（約 3,400 篇；預設讀站內 DB，背景依官方發佈時段排程同步、每週 diff 全量對帳）。使用者問本週慶祝活動、最新版本更新內容、新角／新關卡／合作活動、維護或系統公告時先查這裡；不帶 `id` 列最新（附分類統計 `categories`），帶 `id` 回傳單篇全文（純文字，上限 12,000 字，超過標記 `truncated`）。回應附資料更新時間（DB：`data_synced_at`／`data_synced_ago`／`data_full_synced_at`；live：`fetched_at`）。`live:true` 直接呼叫官方公開 API 即時查詢（單次 1 個請求、60 秒快取＋節流）——只在 `data_synced_ago` 已明顯過時或需要比 DB 更新的資料時才用，平常不要帶。引用時附原文 `url` 並說明出自官網公告 | `id`（WordPress post ID）、`query`（關鍵字，可多詞）、`category`（慶祝活動／公告／新聞稿／版本更新／遊戲新聞／綜合公告／特別公告／系統公告／十萬個為神魔／故事／排行榜類…）、`since`（`YYYY-MM-DD` 台灣時間或 RFC3339）、`limit`（預設 8，上限 30）、`live`（布林，預設 false＝讀站內 DB；true＝即時呼叫官方 API） |
| `tos_terms` | 社群術語表：黑話、簡稱、玩法與隊伍類型用語（詞義／分類／別名／出處） | `query`、`category`（轉珠／組隊／養成／關卡／活動／資源／卡片／社群）、`limit` |
| `tos_team_skill` | 隊伍技原文與發動條件（來源 tos-tools，約 4,900 條）：無視盾、增傷、轉化、擋死等 | `card`（編號／名稱／別名，查該卡全部隊伍技）、`query`（關鍵字檢索描述與條件；同內容技能會合併，代表卡取現行版本）、`limit` |
| `tos_remember` | 寫入 Agent 筆記：學到的機制、更正、使用者確認；遠端可帶 `propose=true` 寫入後直接投稿共用層審核 | `kind`、`key`（卡號／卡名／關卡／術語）、`text`、`source`、`status`（confirmed／unverified）、`ref`、`id`（更新既有筆記）、`propose` |
| `tos_propose_note` | 把自己在遠端 tos-ai.app 的私人筆記投稿共用知識層（達人／管理員收到通知審核；採納後全體可用、退回維持私人；結果以站內通知告知）或撤回投稿 | `id`（私人筆記編號）、`action=submit\|withdraw` |
| `tos_refresh` | 管理員強制觸發站內資料刷新（背景執行，立即回傳，與 cron 共用防重入鎖）：`delta` 維基增量（預設）／`official` 官方 gameAsset／`news` 官方消息／`weekly` 完整刷新；以 `action=status` 查進度。只會抓來源現有內容——來源未更新或官方無文字時不會修正文字，需改以 `tos_remember` 記錄更正或告知使用者 | `action=start\|status`、`job` |
| `tos_recall` | 召回 Agent 筆記（confirmed 優先；每次召回累計 hits） | `query`、`kind`、`limit`（預設 20） |
| `tos_checkup_profile` | 已匯入本機的健檢中心背包快照（支援條件過濾，避免 6★ 卡被截斷） | `uid`、`attr`、`race`、`min_star`、`max_star`、`tag`、`query`、`only_max`、`limit`（預設 30） |
| `tos_checkup_rank` | 背包 × 極限通關隊伍：含進化/切換形態/造型等效卡、含變身與隊伍技標籤的缺卡同標籤替代推薦 `substitutes`，以及隊伍技條件告警 `activation_warnings` | `stage`、`uid`、`top`（每位隊長保留的隊伍數） |
| `tos_checkup_popular` | 全體玩家常用隊長、常見隊員、建議關卡／隊伍 | `action=leaders\|members\|floors\|teams`、`leader_id`、`floor_id`、`limit` |
| `tos_level_calc` | 召喚師等級／經驗值計算機（巴哈 TW2417 試算表 v2.7，1–2000 等）：升等所需場次／體力／需回體次數（約，已扣升等回體）、打 N 場會到幾等、隊伍空間達標等級、單場經驗加成換算（公會等級／Terry／經驗瓶）與等級查詢。to_space 沿用與 to_level 相同的跨級累計體力模型（原表「目標隊伍空間」分頁不累計溢餘，回體次數會與原表不同） | `mode=to_level\|to_space\|to_runs\|lookup`、`level`、`exp` 或 `exp_percent`、`target_level`／`target_space`／`runs`、`exp_per_run` 或 `base_exp`＋`guild_level`／`terry`／`exp_bottle`、`stamina_per_run`、`current_stamina`、`count` |

**CLI 對照**（同一份查詢邏輯；`--json` 取結構化輸出；`--db` 或環境變數 `TOS_DB` 指定資料庫）：

```text
tos-tool search <關鍵字> [--kind card|skill|stage|chronon|dragonware] [--attr 水] [--race 人類] [--min-star N] [--max-cost N] [--limit N] --json
tos-tool retag [--dry-run] [--json]                                                # 依最新 parser 規則離線重算 tags／skill_tags／card_tags／FTS（免重爬維基）
tos-tool card <編號|名稱|別名> --json
tos-tool skill <技能名> [--kind active|leader|combo|enemy|team] --json
tos-tool enemy [關鍵字] [--family 家族] --json
tos-tool families --json        # 敵技家族清單（策展＋未策展，依成員數排序）
tos-tool stage <名稱|頁面> --json
tos-tool stages [--category 地獄] [--since 2026-12-01T00:00:00Z] --json
tos-tool tag <名稱|slug> --json # 標籤定義＋解盾對策＋持有卡片
tos-tool tags [--kind card|enemy|leader|team] --json
tos-tool counters <敵技名/家族> --json
tos-tool stats --json           # 新鮮度（meta：scrape_full_at / scrape_inc_at / schema_version）
tos-tool image card <編號|名稱> [--out-dir 目錄] [--force] [--no-image] [--png] --json   # 攻略圖卡（角色圖）
tos-tool image enemy <敵技名> [--out-dir 目錄] [--force] [--png] --json
tos-tool image stage <關卡名> [--out-dir 目錄] [--force] [--png] --json            # 關卡圖卡（逐波＋敵技）
tos-tool image check [--out-dir 目錄] --json                                       # 過期／損壞圖卡清單
tos-tool extreme import [--keyword 通關隊長彙整] [--thread N] --json               # 匯入巴哈彙整串與試算表
tos-tool extreme reimport [--sheet ID] --json                                      # 以既有資料重算對位（不重抓巴哈）
tos-tool extreme list --json                                                       # 已匯入的串／隊伍／已對位關卡
tos-tool extreme rank --stage <關卡|編號> [--limit N] --json                       # 隊長／成員／出場統計排行
tos-tool extreme rank --global --json                                              # 全域隊長排行
tos-tool extreme rank --card <編號> --json                                         # 某卡出現的關卡
tos-tool forum crawl [--keywords 術語,新手,組隊] [--latest-pages N] [--max-pages N] [--max-threads N] [--refresh] --json  # 爬取巴哈社群文章
tos-tool forum search <關鍵字> [--type 攻略|心得|密技|討論] [--limit N] [--live] --json  # 檢索社群文章（摘要；--live 即時查巴哈站內搜尋）
tos-tool forum thread <編號|網址|標題> [--max-chars N] [--live] --json               # 討論串第一樓全文（--live 即時從巴哈抓、不寫入 DB）
tos-tool forum list [--type 攻略] [--limit N] --json                                # 已收錄文章清單
tos-tool forum stats --json                                                         # 社群語料統計
tos-tool forum seed-terms --file <json>                                             # 匯入術語表（全量替換）
tos-tool forum export [--out DIR] [--batch N] [--max-chars N]                       # 匯出語料批次（Markdown）
tos-tool term [關鍵字] [--category 轉珠] [--limit N] --json                          # 查社群術語表
tos-tool team-skill <卡片> [--json]                                                # 隊伍技原文與發動條件
tos-tool team-skill --query <關鍵字> [--limit N] --json                              # 檢索隊伍技描述與條件
tos-tool team-skill fetch [--import=false]                                         # 下載 tos-tools 隊伍技並匯入（純 Go）
tos-tool team-skill import [--file path]                                           # 匯入既有 JSON（全量替換）
tos-tool checkup login --uid <UID>                                                 # 驗證碼由 stdin 或 TOS_CHECKUP_AUTH 讀取
tos-tool checkup import [--uid <UID>] --json                                       # 匯入背包（同卡多副本取最強）
tos-tool checkup rank --stage <關卡|編號> [--top N] [--teams N] --json             # 背包能組出的極限通關隊伍
tos-tool checkup popular leaders|members|floors|teams [...] --json                  # 全體玩家統計
tos-tool checkup status|show|logout --json                                         # 登入狀態／背包／登出
tos-tool level-calc --level 1062 --exp 126382 --target-level 1089 --exp-per-run 160380 --stamina-per-run 120 --json  # 召喚師等級計算機（同 tos_level_calc）
tos-tool news list [--category 慶祝活動] [--q 合作] [--since 2026-12-01] [--limit 8] --json  # 官方網站消息（news get <id> 單篇全文；同 tos_official_news）
```

註：`families`、`tags` 為 CLI 專有清單命令；MCP 端以 `tos_enemy_skills`、`tos_counters` 替代。

### 輸出圖卡

要「圖」時一律走 `tos_render_image`（MCP）或 `tos-tool image …`（CLI），不要自行改寫 SVG、也不要假設本機裝了 rsvg-convert／inkscape／ImageMagick。

- **需要 PNG 時帶 `png:true`（CLI `--png`；預設只輸出 SVG）**：需要可直接分享的圖片時用 `png:true`（CLI `--png`）。工具依序嘗試 rsvg-convert、Inkscape，再退到 Chrome／Chromium／Edge／Firefox 無頭模式；成功回傳 `png_file`／`png_bytes`。PNG 為深色滿版（`#0b0f17`），圓角外不露白。
- **轉檔安全性**：PNG 先寫入同目錄唯一暫存檔，驗證（檔頭、尺寸、IEND）通過才改名到正式檔名；轉檔失敗不會覆蓋或刪除既有的有效 PNG。
- **尺寸與解析度規範**：卡片／敵技與短關卡（`< 8` 波）SVG 邏輯寬度為 `900`；長關卡（`stage` 且 `>= 8` 波）自動採雙欄寬版，邏輯寬度 `1400`，高度依內容計算。PNG 預設以 **2× 邏輯尺寸**光柵化（例如 `1400×1800` → `2800×3600`），SVG 本體仍維持原本 `viewBox`；為符合單張圖 5 MiB（`MaxToolImageBytes`）與 cairo／容器記憶體上限，工具會在超過門檻時無損重壓或依 `2× → 1.5× → 1.25× → 1×` 降階。若最終仍超過 5 MiB 或超出安全尺寸上限，會刪除殘留 PNG 並回報 `png_error`（MCP 改隨結果附上 SVG）。
- **轉檔失敗**：結果帶 `png_error`，`file` 指向的 SVG 仍有效。先回報錯誤原因再決定：可直接送 SVG；若一定要 PNG，用 Firefox 無頭模式手動轉（不需額外套件，超大型頁面若超過無頭視窗安全高度會失敗）：
  `firefox --headless --window-size=<W>,<H> --screenshot out.png file:///<絕對路徑>.svg`
  Chrome／Edge 需再加 `--user-data-dir=<空的暫存資料夾>`、`--headless=new`、`--force-device-scale-factor=1`、`--screenshot=<路徑>`；缺暫存 profile 時可能不輸出檔案。`--window-size` 須與目標寬高（預設 `1×` 為 SVG `width`/`height`；高解析為 `2×` 且需改寫 SVG 根節點 `width`/`height` 同時保留 `viewBox`）一致，否則會裁切或留邊。
- **快取與重轉**：manifest 記錄 `png_file`／`png_bytes`，SVG 未變時不會重轉；要重新抓角色圖或強制重轉用 `force:true`（CLI `--force`）。`tos-tool image check` 會列出 SVG 過期、PNG 遺失或大小不符的項目。
- **不要用 ImageMagick**：Windows 上的 `convert` 是系統內建的磁碟轉換工具（convert.exe），不是 ImageMagick，誤用會動到磁碟分割。

### 極限通關排行與背包媒合

使用者問「這關大家都怎麼組／有哪些隊伍／我的背包能不能打」時，先查彙整資料，再回到卡片與敵技驗證。

- **資料語意**：`tos_extreme_rank` 的隊伍來自巴哈「通關隊長彙整」串連結的 Google 試算表，是社群**實際極限通關投稿**，不是理論隊。每隊含隊長、隊員、戰友、樓層與註記；帶 `teams=true` 可看每隊明細（`floor_author` 是該樓巴哈回文作者），`team_card=<卡號>` 篩含該卡的隊伍，容易辨認「誰用什麼隊打過」；**多數投稿只列關鍵卡片**（`card_count` 是投稿張數，`record_complete` 才表示列滿 4 名隊員），不要把部分名單講成完整 6 人隊。「出場統計」是試算表自己的計數。**leaders／members 排行只列前 `limit` 名（預設 20）**：排名清單沒看到某張卡不代表它沒出場（例如投1隊的隊長會被擠出榜外）——查特定卡是否出現在這關要用 `team_card=<卡號>`，查該卡出現過的關卡用 `card=<卡號>`（超過 limit 會回 `truncated` 與 `note`，可調高 `limit` 上限 200）。`threads[].error` 非空時表示該串上次抓取失敗，隊伍仍是舊資料。**`team_count=0` 只代表目前沒有入庫的投稿**：新開關卡可能尚未同步、或該關沒有彙整串——不可直接說沒有人通關，先 `tos_forum_search` 查該關「彙整」串回文，或用 `tos_extreme_refresh thread=<彙整串編號或網址>` 補抓後再查，並告知使用者資料的 `fetched_at` 更新時間。
- **關卡對位**：同名挑戰任務每個月是獨立 `stage`；`--stage "挑戰任務 LV.10"` 會挑彙整資料最多的月份，若使用者指名月份（如 2025/12），先 `tos-tool stage "挑戰任務 LV.10" --limit 200 --json` 找該月 `stage.id`，再 `--stage <id>`。`stage_id=0` 是尚未對位的資料，**不要引用**。
- **後期 LV.9 多數月份沒有彙整**（難度偏低），月挑戰榜以 LV.10／Extra 為主；缺資料就明說，不要用其他月份遞補。
- **背包媒合**：`tos_checkup_rank` 以「投稿列出的隊長與隊員皆持有」算可組出；**戰友可借用、不列入需求**。投稿常只列關鍵卡片，回覆時要說明「依投稿名單」、必要時附上 `card_count`／`record_complete`，不要宣稱已驗證完整隊伍。背包快照來自使用者主動登入健檢中心（`checkup login`／`import`），驗證碼只在使用者手上，Agent 不得代為登入或索取。
- **常用排行**：`tos_checkup_popular` 的 `count` 欄位是**名次**（1＝最常用；隊員組合同分同名次），不是使用次數；回覆時說「第 N 名」而不是「N 次」。`leaders`／`members`／`floors`／`teams` 免登入即可查。
- **育成狀態**：本機只有卡片滿等等級（`max_level`），所以輸出「滿等」；技能等級與昇華等級照原值顯示。官方 All Max／Dual Max 需要 maxSkill／maxRefine，本工具不臆測。
- **引用禮貌**：引用隊伍時附上巴哈樓層（`floor`）與原串精神；不要重新散布整份試算表。

### 社群知識與術語（巴哈）

使用者用黑話、問「現在大家都怎麼玩／有哪些隊伍類型」、或需要玩家觀點的攻略心得時：

- **來源**：巴哈神魔板文章第一樓（本機 `forum_threads`）與自語料整理的 `community_terms`。社群內容是玩家觀點、**新舊混雜**（2013 至今）；機制與數值以維基資料庫（`tos_get_stage`／`tos_counters`）為準，社群資料只補「玩家怎麼講、怎麼選」。
- **術語**：`tos_terms` 查黑話（`query`、`category`＝轉珠／組隊／養成／關卡／活動／資源／卡片／社群）。術語分「現行／歷史」；回答時不要把已淘汰的舊詞當現行機制，引用時可附出處討論串。
- **文章**：`tos_forum_search` 中文 bigram 檢索（先 AND、無結果才 OR，命中回文附 `reply_floor`／`reply_snippet` 且支援角色名展開為卡號）；`tos_forum_get` 取第一樓全文與已收錄回文（`reply_posts`，上限 1,000 則）。需要補抓某彙整串全部回文時可用 `tos_forum_refresh`（`thread=<編號>`）。
- **即時查巴哈（不清楚就抓）**：站內查無結果、或使用者提到站內還沒收錄的新詞／新簡稱／新卡／新活動／剛發的文（例如社群突然冒出的時光牌俗稱），先 `tos_forum_search` 帶 `live:true` 直接即時查巴哈站內搜尋（附摘要片段與總筆數 `total`；標題與回文都會命中，`article_type=reply` 時 `floor` 為樓層、`related=true` 是同串其他命中，社群簡稱常只出現在回文／彙整樓層裡；`total=0` 時 note 會提醒——可拆短關鍵字或換同義詞再查，仍查無就老實說巴哈也查不到，**不要臆測對應**）；找到討論串後用 `tos_forum_get`（`thread=<編號>`，`live:true`）即時讀第一樓與回文（不寫入 DB，所有使用者可用，結果快取 60 秒、自動節流；非「彙整」串預設只抓回文第一頁並標 `replies_partial=true`，要更多頁須帶 `all_replies=true` 或 `max_pages>1`，回文最多 30 頁）。
- **即時刷新**：查無資料、或使用者提到「最近板上在討論」時，用 `tos_forum_refresh`（預設最新 5 頁、最多 40 串；`keywords` 指定主題）。它是同步長時工作（每串約 0.6～0.8 秒）：期間其他工具仍可用、可取消。
- **整理檔**：`references/community.md` 收錄轉珠／組隊技巧、玩法模式、隊伍類型與版本演進（含舊術語標注）；引用社群說法時附討論串編號與標題，不要重新散布全文。

## 攻略思考流程

固定八步，每步寫明呼叫什麼、看哪些欄位。

**1. 釐清目標**
- 先問清楚：要組隊、單關攻略、解某盾、卡片推薦，還是新關卡清單？目標波次是否只有王關？
- `tos_db_stats` 看 `meta.scrape_inc_at`；新關卡用 `tos_list_stages`（`category`／`since`），卡片用 `tos_search kind=card`。

**2. 讀關卡**
- `tos_get_stage stage=<關卡名或頁名>`；同名多子關卡會全部回傳（地獄級／Extra／夢魘級分開），先確認要打哪一個。
- 看 `stage`：`category`、`battles`（層數）、`stamina`、`limit_text`（入場限制原文）、`series`、`open_record`；**先看自動摘要 `briefing`**（`gimmicks` 整關敵技家族、`counter_tags` 所需解盾標籤、`suggested_time_cards`、`warnings` 雙血／隨機／起結有序警告）與 `scene_skills`（由 `{{關卡數據注釋}}` 或 10xxx 敵技關聯出的場景技）。
- 看 `waves[]`：`idx`、`enemy_name`、`card_id`、`attr`／`card_attr`、`hp`、`damage`、`def`、`cd`、`flags`、`es_ids`、`es_names`、`note`。`hp/damage/def/cd` 是保留原始格式的字串（可能含標記），比較前先解析數值，勿自行換算。
- 每波帶回的 `skills[].effect` 可直接用；需要 `detail` 原文再 `tos_get_skill`。

**3. 逐波列敵技**
- 對每波 `es_names` 逐條 `tos_get_skill kind=enemy`（或直接用 `tos_enemy_skills`），讀 `name`、`effect`、`detail`、`family`、`src_id`。
- `es_ids` 是維基敵技 id（例：首消水符石盾 id=909），可作穩定外部鍵；`es_names` 空缺＝該敵技尚未入庫，見「每週更新」。
- 一個波次可同時多個敵技（es 多值）；組合模板以「 ‧ 」串接，逐段處理，不可只看第一段。

**4. 家族判定（順序不可顛倒）**
- 優先序：`name` 關鍵字（權威）＞ `link` 家族頁（`skill.family`，輔助）＞ `effect/detail` 關鍵字（僅前兩者都判不出時作退路）。
- 引擎已在技能標籤回報家族 slug（如 `enhanced-shield`、`puzzle-shield`），另有三個跨家族旗標以 slug 原樣顯示：`enemy-uncontrollable`（無法控制）、`enemy-ignores-reduction`（無視減傷）、`enemy-ignores-undying`（無視意志）。
- 單一敵技最多回報 10 個家族；`link=敵人技能/NNN` 屬轉引、不帶家族語意，勿據此判家族。

**5. 硬解與軟解**
- `tos_counters enemy=<敵技全名、統稱或家族>`：取 `matches[].tag.counters[]`——`type=card_tag` 為硬解標籤（附 `note` 中文名）、`strategy` 為軟解；`counter_cards` 是主動／隊長範例卡、**`team_skill_counters` 是隊伍技解盾（含發動條件 `activate`）**、**`time_card_counters`／`time_cards` 是可直接處理此盾的 L5 時光牌**。
- 硬解落地：`tos_find_cards_by_tag tag=<標籤中文名>`（如 `無視拼圖盾`、`固定版面`、`解鎖`），再用 `tos_get_card` 逐張核對。
- 同族不同參數用 `effect` 原文決定軟解方向（Combo 4+ 要拉高、上限型 ≤14 反要壓低）。

**6. 組隊與條件盤點（先盤點條件 → 再枚舉策略 → 再做取捨）**
- 對每張候選卡 `tos_get_card`：`attr`、`race`、`star`、`cost`、`max_level`、`active_skill`／`leader_skill` 的完整 `effect`（**逐條看主動技的多選一選項與條件式分支**）與 CD/EP，並一併核對自動附帶的 `variants`（同角色現代高星變體提醒）、`synergy`（進化／變身／合體／造型／羈絆／推薦龍刻）與條件適配 `time_cards`（每隊限帶 1 張）。
- **重複成員規則**：《神魔之塔》預設**允許隊員格重複放入同一編號／同名召喚獸（複製人）**，例如疊加多張狂三觸發人數加成與減少刻印消耗；僅在關卡 `limit_text`／場景技明寫「不可有重複成員」或個別隊長／隊伍技明寫「沒有重複的成員」時才禁止。另核對：屬性相剋（水剋火、火剋木、木剋水、光暗互剋）、種族／屬性／星數限制（`limit_text`）、空間合計 ≤ 玩家上限、變身／合體鏈完整（`transform_to`／`merge_from`）。
- **建立「隊伍條件清單」**：針對目標隊伍的隊長、戰友與每一位隊員（含重複卡），逐條列出其隊伍技與主動技（包含各選項）之**觸發條件與資源代價**（如指定隊長／戰友、隊中只有特定系列／種族、消耗刻印／EP、開技代價等），逐項標記「**已滿足／可滿足／不可滿足**」與滿足方式；戰友的主動技一律可用，不可漏算。
- **逐波枚舉可用策略再取捨**：對每波關鍵敵技，至少比較可用解法（隊伍技內建無視、主動技多選一／直傷／百分比消耗／延遲／CD+X／排珠、戰友技、龍刻／武裝脈動、時光牌、手轉軟解），寫明提供者（卡 ID／技能 ID／龍刻／時光牌）與代價／風險（刻印或 EP 消耗、全系列要求、深淵滅襲等反殺陷阱），再選擇執行路線並說明理由。
- **斷言「做不到」前強制複檢**：在結論寫「這隊做不到／沒有這張卡／過不了」前，必須先重檢：① 是否誤把預設合法的複製人當成禁止重複；② 是否漏掉主動技選項或條件式效果（例如 `#11330` 刻刻帝「十二之彈」在全約戰＋隊中狂三含施放者本身共 3 張即達 100% 總血消耗，10%＋30%×3；僅刻印減耗才採自身除外）；③ 是否漏看戰友技、隊伍技或替代卡。結論需附依據（卡 ID、技能 ID、關卡波次），資料無法確認時標「（待確認）」並可直接向使用者求證。
- **先查隊伍技，再配解盾**：隊伍技不在維基資料庫（`skills.kind` 無 team），但本機 `team_skills` 表已收錄（來源 tos-tools，約 4,900 條）：先 `tos_team_skill card=<隊長或關鍵成員>` 讀原文與發動條件，或用 `tos_team_skill query=<關鍵字>`（如「無視拼圖盾」「轉化」）找哪些卡內建解盾。注意社群統稱與官方名稱不同（玩家「拼圖盾」＝官方「指定形狀盾」；「塗珠」＝官方「轉化」），標籤欄用的是玩家詞、內文用官方詞，兩邊都可搜；相同技能的進化型態會合併為一筆（代表卡取現行版本，其他卡列 `also_on`）。檢查哪些盾其實由隊伍技解決（例：司波深雪「以司波深雪作隊長＋【魔法科高中的劣等生】戰友」時，移動符石會轉化觸碰符石並無視攻前盾／固定連擊盾／反首消盾等），避免重複配卡或把不成立的硬解算進去——**發動條件（隊長／戰友／成員）必須逐條核對**。查無資料再 `tos_forum_search`／`tos_terms` 或問使用者；`references/cases.md` 有個案示範（含狂三回歸案例）。
- **查筆記再作答，學到就寫回**：回答前可 `tos_recall` 召回本機 Agent 筆記（先前的更正與使用者確認）；學到新機制、發現資料有誤、或使用者親自確認某件事時，用 `tos_remember` 寫回（使用者確認設 `status=confirmed`，來源自動標日期；其餘 `unverified`）。`tos_get_card` 會自動附上該卡相關筆記。在遠端 tos-ai.app 模式想把自己確認的更正／知識提供給所有人時，用 `tos_remember(propose=true)` 或 `tos_propose_note id=<編號>` 投稿共用層（審核通過前仍只在自己筆記中；審核結果會以站內通知告知；可用 `tos_propose_note action=withdraw` 撤回）。資料過時需要刷新時，管理員可用 `tos_refresh`（背景執行，先回傳 started，再以 `action=status` 查詢）；刷新只會抓來源現有內容，來源本身未更新時不會產生新文字。筆記是累積知識、非官方資料，衝突時以遊戲內文字為準。
- 需要實戰參考時：`tos_extreme_rank stage=<關卡>` 看社群極限通關的隊長／隊員與出場統計（背景每 5 分鐘自動同步新回文；回傳 `threads` 可看 `fetched_at`）；要知道「誰打過／用什麼隊」帶 `teams=true` 或 `team_card=<卡號>`（`floor_author` 為該樓巴哈回文作者；排行只列前 `limit` 名，沒上榜不代表沒出場）；`team_count=0` 時不可斷言沒人通關，先用 `tos_forum_search` 查彙整串回文，或 `tos_extreme_refresh thread=<編號|網址>` 補抓（一般使用者可用 thread 模式（限已收錄的「通關隊長彙整」串）；同串成功更新後 5 分鐘內會回 `cached=true` 與現有 `thread`，`thread.error` 非空時可直接重試）。使用者貼上新的彙整串或查無近期關卡時，先用 `tos_extreme_refresh thread=<編號|網址>` 即時刷新，再帶回傳的 `thread.stage_id`（以字串傳）查 rank——同名挑戰任務用名稱查會挑彙整資料最多的月份，不一定是你剛刷新的那個月；`updated=false` 看 `summary.errors`（`thread.error` 標示試算表抓取失敗的串，其 `record_count` 為舊值），`thread.status` 為 `no_sheet`／`no_stage` 代表該串沒有可查隊伍（後者要先更新關卡資料）。使用者已匯入背包時用 `tos_checkup_rank stage=<關卡>` 找「可完整組出」的隊伍與缺卡，再把候選卡逐張 `tos_get_card` 核對技能與限制。彙整隊伍只是起點，敵技對應仍要回到 `tos_counters` 驗證。

**7. 風險清單**
- 逐項掃：無法控制（`enemy-uncontrollable`）、無視減傷／無視意志（百分比扣血、自爆不可用普通減傷扛）、先制／突擊、附加消除、技能封鎖／重置、終結倒數、雙血第二段換技。
- 每項都要給「應對」或「無解→硬減傷／速殺」的明確處置，不能只列不管。

**8. 輸出結論**
- 順序：結論（可過關隊伍＋關鍵卡）→ 逐波打法（每波：敵技→處理）→ 風險與替代方案 → 不確定標記。
- 所有「待驗證」家族與 DB 缺漏都寫明，並建議使用者以遊戲內文字核對。

## 解盾對照表

本表把實戰最常撞到的 40 個敵技家族，對到「可搜尋的卡片功能標籤」（硬解）與「不依賴特定卡的打法」（軟解）。家族名稱後括號內為 `internal/parser/taxonomy.go` 的 slug（與標籤引擎一致）；硬解欄使用 `CardTagDefs` 的中文標籤名，可直接作為 `tos_find_cards_by_tag` 的 `tag` 參數（中文名或 slug 皆可）。機制欄的百分比與顆數是常見變體，實際數值一律以 `tos_enemy_skills`／`tos_get_stage` 回傳的 effect 原文為準；標「（待驗證）」者不可當定論。

建議流程：`tos_get_stage`（取逐波敵人與敵技）→ 依下方「判定優先序」把敵技歸到家族 → `tos_counters`（參數用敵技名或家族中文名）取機制、硬解標籤與範例卡 → `tos_find_cards_by_tag` 找卡 → `tos_get_card`／`tos_search` 核對卡片存在、屬性／種族／空間與關卡限制。

### A. 防禦盾類
| 家族（中文） | 分組 | 機制（一句，含關鍵數字） | 硬解卡片標籤（taxonomy.go 的 card_tag 中文名） | 軟解策略（一句） |
|---|---|---|---|---|
| 強化盾（`enhanced-shield`） | A | 只受強化符石造成的攻擊傷害；非強化攻擊傷害減至 1 | 無視強化盾、符石強化 | 帶轉化強化珠的卡覆蓋整版，或帶無視強化盾卡直接輸出 |
| 屬性符石盾（`attr-rune-shield`） | A | 消除一組 ≥4 粒指定屬性符石後，該屬性造成的攻擊傷害無效（只計消除符石）；累積型改為累積消除 N 粒觸發 | 直傷、固定版面、無視累積符石盾 | 該屬性每組只消 ≤3 粒，或改用其他屬性／兼具輸出；避免大量消珠的龍刻脈動 |
| 指定屬性盾（多屬盾）（`spec-attr-shield`） | A | 必須同時消除指定的 2–5 種屬性符石才造成傷害；每缺一種敵人回復自身 10% 生命力 | 無視二屬盾、無視三屬盾、無視四屬盾、無視五屬盾、五屬心版面、五屬版面 | 固定版面或排珠湊齊指定屬性；隨機型每回合可能變，優先速殺 |
| 全消盾（首消全屬性盾）（`first-clear-all-shield`） | A | 首批消除必須消盡版面上所有指定屬性符石，否則傷害無效（效果文常寫減至 1；只計首批） | 無視全首消盾、無視首消全版盾、固定版面 | 只計首批：先數清指定屬性珠量再排路線；固定版面一步到位 |
| 拼圖盾（指定形狀盾）（`puzzle-shield`） | A | 需以指定形狀（6–7 顆）填滿版面上的框（可超出框），否則傷害減至 1；框每次敵人攻擊後改變 | 無視拼圖盾、固定版面、排珠、延長轉珠時間 | 先看清框形與位置再排；剋屬／強化拼圖需同時滿足屬性與強化 |
| 十字／L字／T字盾（`letter-shape-shield`） | A | 需消除指定形狀（十字／L／T）的 ≥N 組符石才造成傷害 | 無視十字盾、無視L字盾、無視T字盾、排珠 | 注意組數與相連判定；固定版面可預排形狀 |
| 粒數／數字盾（`number-shield`） | A | 首消必須剛好／至少／至多 N 粒符石（或數屬各 N 粒、組數相等），否則傷害無效 | 無視數字盾、排珠 | 排珠時精算每組粒數；粒數相等盾需各屬性粒數相同；追擊型未達標會被追打 |
| Combo盾（`combo-shield`） | A | 首消 Combo 需達 N 或落在指定區間才造成傷害；追擊變體未達標時敵人追加攻擊 | 無視固定連擊盾、增加Combo、增加Ex.Combo | 排珠拉高 Combo；上限型（≤N）反而要壓低 Combo；追擊型未達標先補血／減傷 |
| 攻前盾（`pre-attack-shield`） | A | 敵人第一次攻擊（CD0）前，我方任何傷害減至 1，首攻後解除 | 無視攻前盾、減傷、意志 | 首回合防守（減傷／意志／迴避），等敵人先攻後再爆發 |
| 種族／屬性防禦（`family-defense`） | A | 對特定種族或屬性來源的傷害減免 75%–95%；「屬性外」＝該屬性以外全部減免 | 無視敵身減傷（待驗證）、破防 | 改用不被防禦的種族／屬性輸出（如「獸外防禦」→ 用獸隊） |

### B. 珠害類
| 家族（中文） | 分組 | 機制（一句，含關鍵數字） | 硬解卡片標籤（taxonomy.go 的 card_tag 中文名） | 軟解策略（一句） |
|---|---|---|---|---|
| 中毒（`poison`） | B | 每回合扣除我方總生命力 X%（常見 30%–90%），直至敵人死亡 | 防毒、回血、吸血 | 速殺縮短回合；高回復隊硬扛；防毒為最穩 |
| 百分比扣血（`hp-drain`） | B | 每回合按我方最大生命 X% 扣血（常見 10%–100%），無視所有減傷與意志 | 硬減傷、回血、增傷 | 普通減傷與意志無效，只有硬減傷可擋；速殺或高回復維持血線 |
| 燃燒符石（`burning`） | B | 觸碰燃燒位置即扣總生命 10%／20%；可為縱向、橫向、雙重或軌跡燃燒 | 無視燃燒、排珠、回血 | 排路線避開燃燒格；軌跡燃燒需預判；高回復扛 |
| 風化符石（`weathered`） | B | 每回合移動前隨機風化 N 粒；觸碰即停止移動並扣固定傷害（約 3000–15000） | 風化符石處理、排珠 | 路線避開風化珠；用處理卡清掉；敵人死亡後風化符石不消失（部分） |
| 電擊符石（`electrified`） | B | 移動前電擊 N 粒；被電擊符石未消除 → 該回合對敵人傷害＝0；觸碰即停止移動 | 無視電擊、電擊符石處理 | 優先消除電擊珠；預留路線；處理卡清珠 |
| 石化符石（`petrified`） | B | 移動前石化 N 粒；消除石化符石四側 1 格可解除 | 石化符石處理、排珠 | 消石化珠四側 1 格解除；淺眠型需 N 倍傷害打醒（待驗證） |
| 凍結／冰封符石（`frozen`） | B | 冰封符石 N 回合內不可消除；另有凍結圍城、雪花形冰封 | 凍結符石處理、固定版面 | 排珠繞開冰封格；等回合解除；用處理卡清 |
| 黏附／黏腐（`sticky`） | B | 黏附位置一經觸碰即停止移動；黏腐＝黏附＋腐蝕複合（待驗證） | 無視黏腐、排珠 | 避開黏附格、縮短路徑；斜轉規劃 |
| 鎖定符石（`locked`） | B | 每回合鎖定場上某屬性；每消除 1 粒鎖定符石全隊攻擊力 −10%（龍刻脈動視同消除） | 固定版面、排珠 | 控制鎖定珠消除量；注意龍刻脈動視同消除；帶高倍率抵銷減攻 |
| 腐蝕（`corroded-rune`） | B | 腐蝕符石／位置，觸碰或滯留受罰（細節待驗證） | 無視腐化、排珠 | 排路線避開腐蝕軌跡 |
| 弱化符石（`weakened`） | B | 符石被弱化（效果降低 10%／20%）或弱化鎖定，消除受懲罰 | 弱化符石處理、排珠 | 優先轉化／清除弱化珠；遞減型每回減少 5 顆 |

### C. 版面類
| 家族（中文） | 分組 | 機制（一句，含關鍵數字） | 硬解卡片標籤（taxonomy.go 的 card_tag 中文名） | 軟解策略（一句） |
|---|---|---|---|---|
| 轉換符石（`rune-conversion`） | C | 敵人定期把符石轉成指定／相剋屬性；含攻後轉、每回轉、橫縱輪轉 | 固定版面、還原版面、符石轉化 | 固版／轉珠覆蓋敵人的轉化；攻後轉／每回轉會反覆干擾 |
| 幻變／幻界／移形換影（`illusion`） | C | 符石外觀與實際屬性不一致（移形換影：火幻暗、心幻水）；幻界把某區域轉為屬性 | 無視移形換影、固定版面、還原版面 | 記住真實屬性；固定版面重建 |
| 禁消（`rune-ban`） | C | 指定屬性符石不可消除 | 無視符石禁消、水符石兼具、火符石兼具、木符石兼具、光符石兼具、暗符石兼具、心符石兼具 | 改用其他屬性輸出或兼屬；固定版面調整 |
| 只能首消（`first-clear-only`） | C | 只有首批消除有效，其後消除無效（常見 4 回） | 無視只能首消、排珠 | 算好再放，一次首消完成；固版直接排 |

### D. 控制類
| 家族（中文） | 分組 | 機制（一句，含關鍵數字） | 硬解卡片標籤（taxonomy.go 的 card_tag 中文名） | 軟解策略（一句） |
|---|---|---|---|---|
| 技能封鎖（`skill-lock`） | D | 封鎖我方主動技能（全體／屬性／側員），進場即生效 | 解鎖、防鎖 | 進場前先開關鍵技能；解鎖卡本身多數無視封鎖；避免依賴技能磨隊 |
| 技能重置（`skill-reset`） | D | 重置我方技能 CD 為不可使用狀態（如首回合隨機重置 2 名成員） | 減CD、回EP | 重置後重新開技；帶短 CD／EP 卡；常駐型效果影響較小 |
| 禁錮（`imprison`） | D | 成員被禁錮無法行動（常見 1–6 回，可指定屬性／種族） | —（無卡片標籤；『防拘束』是隊伍技詞彙，現行 DB 未收錄，需人工核對卡面） | 靠其他成員輸出；減傷／意志撐過 |
| 附加消除（`buff-strip`） | D | 消除我方所有附加效果，並重置受影響成員 CD | 無視附加消除 | 被消後重開常駐；避免依賴長 buff；附消重置會連 CD 重置 |
| 回復歸零（`heal-zero`） | D | 我方回復力變 0／零化／減弱（常見 1–98 回，或減弱 95%） | 減傷、硬減傷 | 回復為 0 期間吸血／溢補失效；高血隊硬扛、速殺、減傷 |
| 轉珠時間縮短（`time-shrink`） | D | 移動符石時間減少（常見 2 秒、減 1–2 秒、減少 50%） | 延長轉珠時間、無視縮時地型 | 延時卡或簡化路線；「硬 2 秒」型可能無法延長（看卡面） |
| 減攻／弱攻（`atk-down`） | D | 我方攻擊力下降（條件式如消除指定珠減攻 10%／20%，或常駐弱攻 50%–90%） | —（詞彙表無對應硬解） | 避免觸發（不消指定珠）；提高 Combo；轉屬；帶高倍率隊長 |
| 狀態異常（`status-ailment`） | D | 對成員施加疲憊、休眠、風壓、麻痺、沉默、封脈等（如 99% 疲憊、麻痺 10 回） | 亢奮、解除疲憊、解除休眠、解除風壓、解除麻痺、解除沉默、解除封脈、防鎖 | 狀態覆蓋（亢奮）或速殺；不同異常不同解 |

### E. 特殊類
| 家族（中文） | 分組 | 機制（一句，含關鍵數字） | 硬解卡片標籤（taxonomy.go 的 card_tag 中文名） | 軟解策略（一句） |
|---|---|---|---|---|
| 越戰越強（動態倍率）（`scaling-attack`） | E | 攻擊力隨血量降低／攻擊次數／Combo 遞增；越攻越強每次 ×2、最多 6 次，第 6 次連擊 | 硬減傷、迴避、意志、增傷 | 越戰越強→壓血後一次爆發；越攻越強→速殺／迴避；拖久必崩 |
| 連擊（`combo-attack`） | E | 敵人一次攻擊多段（連擊 N 下），需分段承受 | 硬減傷、意志、迴避、吸血 | 高血線／減傷 Loop；爆發速殺 |
| 追擊零化（`chase-zero`） | E | 未達指定首消條件 → 我方該回合傷害歸 0，且敵人追擊 | 無視追擊零化、固定版面、排珠 | 達成首消條件（排珠／固版）避免零化 |
| 未消傷害吸收（`unresolved-absorb`） | E | 未消除指定符石時，敵方吸收傷害並回復／反擊（首消吸收-反擊 50%–200%） | 固定版面、排珠 | 消除被吸收屬性或非強化珠；改輸出屬性避免餵血 |
| 突擊／先攻（`surprise-attack`） | E | 進場立即攻擊一次（傷害 10%–100%），無視我方行動 | 意志、硬減傷、迴避、減傷 | 高血線進場；先制盾／意志；減少進場前的損血 |
| 自爆／完爆（`self-destruct`） | E | 敵人死亡或攻擊時自爆造成大量固定傷害（2000–40000），無視減傷與意志，並附帶電擊 | 解除自爆、直傷 | 控制擊殺時機（避開血線）；防爆隊伍技；直傷擊殺 |
| 反擊／反彈（`enemy-counter`） | E | 敵人受擊或攻擊時反打我方（含反彈傷害） | 硬減傷、迴避、意志、減傷 | 減傷／意志扛反擊；控制攻擊次數與時機 |
| 反饋傷害（`feedback-damage`） | E | 違反條件或敵人受擊／死亡時按攻擊力百分比反打（反饋／垂死反饋） | 防反饋、硬減傷、迴避、意志、減傷 | 吻合條件免觸發；帶防反饋或硬減傷／意志／迴避扛下 |
| 兩相消耗／機制消耗（`two-phase-consume`） | E | 敵方發動或攻後按比例消耗召喚師生命力；**屬機制殺，傳統減傷與意志皆無效** | 無視兩相消耗、敵技減傷至 0 | 非反饋傷害：僅黑金伊登 `#11307/#11308`（敵技減傷至 0／無視兩相消耗）等對應機制可解 |
| 加護符石盾（`blessing-rune-shield`） | A | 需場上／首批消除指定數量加護符石，或未達條件僅受少許傷害 | 製造加護符石、無視加乘及敵人技能 | 以主動技／隊伍技添加或掉落加護符石，避開引爆加護珠的技能 |
| 毒蝕／不朽聖果（`holy-fruit-shield`） | A | 高額防禦護盾敵技（聖果與毒龍版本機制） | 無視不朽／毒蝕聖果 | 僅 `#11307/#11308` 隊伍技可全隊無視（需以其作隊長） |

表外仍有同名變體與新機制（如溢補盾、首殺盾、連擊相等盾、強化突破、攻擊次數盾、凝護盾、絕對領域、隱藏／黑白／問號符石、爆破炸彈、化血符石、圍城、屬性轉換／敵轉X、CD干擾、龍脈干擾、終結倒數、殞命輪迴、生命囚錮、復活、能力繼承、地型、場地災害、場景技能等）：直接以 `tos_counters` 查名稱或關鍵字，回傳同為「機制＋硬解標籤＋軟解策略＋家族成員」。完整 100+ 家族見 `references/mechanics.md`。

### 判定優先序（敵技 → 家族）

1. **name（第一順位，權威）**：先正規化（去空白與引號、去等級／數量／前後綴），再以子字串比對家族關鍵字。例：「首消水符石盾」→ `first-clear-all-shield`；「6+Combo盾」→ `combo-shield`。
2. **link 家族頁（第二順位，補充）**：以 `link=` 的家族頁名做正規化後的精確比對（如 `屬性符石盾`、`拼圖盾`）。**link 值為 `敵人技能/NNN` 的模板轉引時不帶家族語意，不可用**；`Template:` 字面等壞值也一併丟棄。
3. **effect／detail 關鍵字（第三順位，退路）**：前兩者都未命中時，才掃描效果原文的家族關鍵字。
4. **組合模板以「 ‧ 」分段、一段一家族**：例如「能力繼承 ‧ 攻後暗橫縱輪轉」＝ `ability-inherit` ＋ `rune-conversion`；逐段比對並從該段抽參數（%、屬性、粒數、回合）。單一敵技最多回報 10 個家族（超出者依家族登錄表順序截斷）；一個敵技可同時屬多家族（如「強化三屬盾」＝強化盾＋三屬盾，需同時滿足）。
5. **反誤判與資料源**：登錄表帶 Anti 關鍵字——`combo-attack` 排除含「盾」「法印」的名稱；`attack-count-shield` 排除「拼圖／擊碎／打擊」。`note=` 只是顯示用模板、非權威；結構化敵技以關卡資料的 es id 為準。

### 名詞對照

| 名詞 | 說明 |
|---|---|
| 首消 | 每回合移動符石後的「首批」消除；盾類只計算首批（敵技原文「只計算首批消除符石」），如首消水符石盾（id=909）。 |
| 追擊零化 | 指定首消條件未達成 → 我方該回合傷害歸 0，且敵人追加攻擊；「無視追擊零化」標籤可繞過。 |
| 硬減傷 | 所受傷害減至 0（`hard-reduction`）；與一般減傷不同，可擋明文「無視所有減傷與意志」的百分比扣血。 |
| 意志 | 首次致命傷害不會死亡（`undying`）；對明文「無視意志」的敵技（百分比扣血、自爆）無效。 |
| 界王拳 | 自身攻擊力巨幅倍化、僅作用自身（`king-fist`）；屬單體高傷收頭，不是全隊增傷。 |
| 附消 | 「附加消除」的社群簡稱；敵技會消除我方所有附加效果，並重置受影響成員 CD。 |
| 雙血 | 同一敵人兩條生命值；維基以 `{{雙血}}` 標記、`stage=` 空字串表示第二段，第二段血量另計、敵技看該段列。 |
| EP 制 | 以 EP 蓄能代替 CD 的技能（維基 `turn=0/minTurn=0` 且給 `ep/minEp`）；對應用「回EP」「EP消耗減少」標籤。 |
| 變身 | 卡片以 `skill2=變身`＋`change=<目標卡id>` 變為另一形態；變身後技能與隊長技以目標卡為準。 |
| 合體 | 以 `merge`（搭檔）＋`mergeto`（結果卡）表示；合體後為獨立卡片模板（不同 id），素材卡需在隊中。 |
| 異空轉生 | 以 `relfrom`／`relto` 表示；一張卡轉生為 1–2 個獨立形態卡（各自 id），素材以 `rel` 分組。 |

## 自我驗證規則

輸出攻略前逐條檢查，未過的項目修掉或標記：

1. **卡片存在性**：每張推薦卡都經 `tos_get_card`；回傳 `matched_by=fuzzy` 時人工核對名稱／編號，近似名不得當成目標卡。
2. **技能—敵技對應**：`tos_counters` 給的 `card_tag` 中文名必須真的出現在該卡 `tag_names`（或技能 effect 原文）；標籤只是初篩，effect 原文才是判準。
3. **家族判定重跑**：以敵技 `name` 對照家族表；name 與 link 衝突時以 name 為準，並在輸出註明差異。
4. **隊伍限制**：逐條核對 `limit_text`（種族／屬性／隊長／戰友／星數／回合上限／NR 不掉落符石）；`limit_text` 為空視為無特別限制，但不可反推其他關卡也無限制。
5. **屬性相剋**：輸出屬性不得被「剋屬盾」或「剋屬攻擊無效」擋掉；敵方屬性以 `wave.attr`／`card_attr` 為準（波次 attr 可覆寫卡片屬性）。
6. **空間**：Σ`cost` 與使用者隊伍等級空間核對；使用者未提供時必須詢問，不得假設。
7. **重複成員（複製人）**：預設**允許**同一編號召喚獸重複放入隊員格；只有在關卡 `limit_text`／場景技明寫「不可重複成員」或隊長／隊伍技明寫「沒有重複成員／只有不同召喚獸」時才禁止重複。
8. **CD／EP 節奏**：關鍵技 `max_cd` 要能在需要的波次前開；EP 技看 `max_ep`／`min_ep` 與資源條件（如「刻印」「心動值」）；遇到技能重置關要留備援。
9. **敵技參數**：百分比、Combo 數、粒數、回合數一律以 `effect` 原文為準，不可用家族通則代替。
10. **雙血／多敵**：`flags` 含「雙血」時確認第二段技能（下一行 stage 空者），不可把第二條血當成另一波漏算。
11. **資料新鮮度**：`tos_db_stats` 的 `scrape_inc_at` 距今 >14 天，或 `es_names` 有缺 → 在結論標「資料可能過期／缺漏」並建議更新。
12. **不確定就標記**：機制屬待驗證（凝護盾、絕對領域、強化突破、攻盾、%數盾…）或 DB 無資料 → 輸出「（待確認／待驗證）」並可直接向使用者求證，絕不腦補數值。
13. **結論與「做不到」複檢**：逐波均須枚舉可用對策與代價後再做取捨，並附依據（卡 ID／技能 ID／關卡波次）；若欲斷言「做不到／不能組」，必須先確認未漏掉複製人、主動技多選項、條件式效果與替代路線。

## 每週更新

- 查近期關卡：`tos_list_stages since=<上次檢查時間 RFC3339>`（可加 `category=地獄` 等）。
- CLI：`tos-tool stages --since 2026-12-01T00:00:00Z --json`、`tos-tool stages --category 夢魘 --json`。
- 增量爬蟲：`tos-scraper --incremental`（預設回溯 8 天，`--days N` 可調；`--only cards,skills,enemies,stages` 限定範圍；`--db` 指定資料庫；全量重建用 `--full`）。每次成功的增量會刷新 `meta.scrape_inc_at`。
- 新鮮度檢查：`tos_db_stats` → `meta.scrape_full_at`、`meta.scrape_inc_at`、`meta.schema_version`；`stages.updated_at` 供 `since` 過濾。
- 建議流程：每週跑一次 incremental → `tos_list_stages since` 上次時間 → 新關卡逐個跑攻略流程；若某波 `es_ids` 有值但 `es_names` 空缺，代表敵技尚未入庫，先更新再回答。

## 常見錯誤

- **把 link 家族當權威**：`link` 常是「敵人技能/NNN」轉引或組合模板殘值；家族一律以 `name` 判定，link 只輔助。
- **把 note 當權威**：`note` 是顯示用模板，可能列舊名稱式模板、與 `es` 不一致或重複；以 `es_ids`／`es_names` 與 skills 表為準。
- **首消與非首消混淆**：全消盾／Combo盾／數字盾／追擊零化只算首批消除；追擊零化未達標是「傷害 0＋敵追擊」，不是一般盾的「傷害 1」。
- **只看敵技名不看 effect**：同名不同參數（中毒 30% vs 90%、Combo 4+ vs 上限型 ≤14）結論可能完全相反。
- **雙血誤判**：`flags` 雙血＝同一敵人第二條血（緊接的 stage 空行），不是新的一波；第二段常換技。
- **組合模板漏判**：以「 ‧ 」切段逐段判家族（最多 10 個），只解第一段會翻車。
- **用普通減傷扛「無視減傷」或將「兩相消耗」誤當反饋**：百分比扣血（無視減傷與意志）→ 只有硬減傷可擋；自爆／完爆同樣無視減傷與意志（硬減傷、意志皆無效）→ 靠防爆隊伍技、直傷擊殺或控制擊殺時機；**兩相消耗／敵攻消耗**則屬機制殺（傳統減傷與意志無效），不可混為反饋傷害，須帶 `enemy-skill-dmg-zero` 或 `ignore-two-phase-cost`（如黑金伊登 `#11307/#11308`）。
- **加護符石盾帶了引爆卻沒造加護珠**：面對 `blessing-rune-shield` 需依靠 `blessing-rune-create`（添加為／轉化為／掉落加護符石）補珠，切忌攜帶會誤爆或清除場上加護符石的技能。
- **龍刻脈動踩鎖定珠**：龍刻脈動視同消除鎖定符石（每粒 −10% 攻），別在鎖定關無腦開龍刻；選配龍刻武裝時記得分辨「脈動技能」與「武裝常駐能力」。
- **敵技家族 slug 當卡片標籤**：家族 slug（如 `enhanced-shield`）不是卡片能力；硬解是 `ignore-*` 類標籤（如「無視強化盾」）。
- **「獸外防禦」方向搞反**：X 外防禦＝對 X 以外全部減傷 → 要用 X 族（或 X 屬）輸出，不是避開 X。
- **模糊命中當確認**：`tos_get_card` 的 `matched_by=fuzzy` 必須再核對名稱與編號。
- **隊伍技用 `tos_team_skill` 查，但仍要核對條件**：維基 `skills.kind` 只有 active／leader／combo／enemy；隊伍技在本機 `team_skills`（來源 tos-tools，非官方）。原文出現「隊長及戰友均為…」「隊中有…」等閘門時，逐條核對實際隊長／戰友組合——經典誤判：把雙達也才成立的「無視砲」算進單達也或深雪帶隊。社群資料與遊戲內文字衝突時以遊戲內為準，不可臆造。
- **2 卡不是極限操作**：彙整的 `card_count=2` 是遊戲最低隊形（隊長＋戰友），不是「碰到下限」；`card_count` 少也可能只是投稿只列關鍵卡（見 `record_complete`）。
- **場景技能與注記**：`tos_get_stage` 現會嘗試由 `{{關卡數據注釋}}` 與 `src_id >= 10000` 的敵技自動組出 `scene_skills` 與 `briefing`；若目標關卡是舊快照且無注記，仍需人工確認 `limit_text` 或遊戲內場景規則，勿臆測。
- **誤以為隊員不能重複（禁複製人）**：神魔之塔預設允許隊員放入多張同編號卡片（常見於狂三疊人數、減刻印消耗或連貫爆發），只有關卡／技能明寫「不可有重複成員」時才禁止。
- **漏掉主動技多選一與條件式效果就斷言做不到**：未讀完整技文（例如 `#11330` 刻刻帝「十二之彈」在全約戰＋隊中狂三含施放者本身共 3 張即達 100% 總血消耗）或未做逐波策略枚舉，容易誤判隊伍無法應對或錯推強制補他卡。
- **換皮＋改名**：官方復刻或推「新模式」多為換皮＋改名（機制沿用、名稱與獎勵更換；使用者確認 2026-12-11，如輪迴、戰慄不定期以新名目回歸）。遇到表上沒有的關卡／模式名，先比對結構與已知模式，別因名字陌生就當成全新機制。
