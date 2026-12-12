-- tos-copilot SQLite schema
-- 所有 statement 皆為 idempotent（IF NOT EXISTS），於開啟資料庫時套用。

CREATE TABLE IF NOT EXISTS meta (
  key   TEXT PRIMARY KEY,
  value TEXT NOT NULL
);

INSERT OR IGNORE INTO meta(key, value) VALUES ('schema_version', '1');

-- ───────────────────────── 卡片 ─────────────────────────

CREATE TABLE IF NOT EXISTS cards (
  id           INTEGER PRIMARY KEY,
  name         TEXT    NOT NULL,
  attr         TEXT    NOT NULL DEFAULT '',
  race         TEXT    NOT NULL DEFAULT '',
  star         INTEGER NOT NULL DEFAULT 0,
  cost         INTEGER NOT NULL DEFAULT 0,
  series       TEXT    NOT NULL DEFAULT '',
  max_level    INTEGER NOT NULL DEFAULT 0,
  hp_min       INTEGER NOT NULL DEFAULT 0,
  atk_min      INTEGER NOT NULL DEFAULT 0,
  rec_min      INTEGER NOT NULL DEFAULT 0,
  hp_max       INTEGER NOT NULL DEFAULT 0,
  atk_max      INTEGER NOT NULL DEFAULT 0,
  rec_max      INTEGER NOT NULL DEFAULT 0,
  active_skill TEXT,
  active_skill2 TEXT   NOT NULL DEFAULT '',
  leader_skill TEXT,
  enemy_skill  TEXT,
  enemy_cd     INTEGER NOT NULL DEFAULT 0,
  enemy_def    INTEGER NOT NULL DEFAULT 0,
  evo_from     INTEGER NOT NULL DEFAULT 0,
  evo_to       INTEGER NOT NULL DEFAULT 0,
  transform_to INTEGER NOT NULL DEFAULT 0,
  merge_to     INTEGER NOT NULL DEFAULT 0,
  merge_from   TEXT    NOT NULL DEFAULT '[]',
  evo_materials TEXT   NOT NULL DEFAULT '[]',
  source       TEXT    NOT NULL DEFAULT '',
  source_stages TEXT   NOT NULL DEFAULT '[]',
  refine       TEXT    NOT NULL DEFAULT '[]',
  wiki_page    TEXT    NOT NULL DEFAULT '',
  raw          TEXT    NOT NULL DEFAULT '',
  updated_at   TEXT    NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_cards_name   ON cards(name);
CREATE INDEX IF NOT EXISTS idx_cards_attr   ON cards(attr);
CREATE INDEX IF NOT EXISTS idx_cards_race   ON cards(race);
CREATE INDEX IF NOT EXISTS idx_cards_star   ON cards(star);
CREATE INDEX IF NOT EXISTS idx_cards_series ON cards(series);
CREATE INDEX IF NOT EXISTS idx_cards_skill  ON cards(active_skill);
CREATE INDEX IF NOT EXISTS idx_cards_lskill ON cards(leader_skill);

-- ───────────────────────── 技能 ─────────────────────────

CREATE TABLE IF NOT EXISTS skills (
  id         INTEGER PRIMARY KEY AUTOINCREMENT,
  name       TEXT NOT NULL,
  kind       TEXT NOT NULL,             -- active | leader | enemy | team | dragoncore | other
  subtype    TEXT NOT NULL DEFAULT '',
  effect     TEXT NOT NULL DEFAULT '',
  detail     TEXT NOT NULL DEFAULT '',
  max_cd     INTEGER NOT NULL DEFAULT 0,
  min_cd     INTEGER NOT NULL DEFAULT 0,
  max_ep     INTEGER NOT NULL DEFAULT 0,
  min_ep     INTEGER NOT NULL DEFAULT 0,
  icon       TEXT NOT NULL DEFAULT '',
  family     TEXT NOT NULL DEFAULT '',
  src_id     TEXT NOT NULL DEFAULT '',
  refs       TEXT NOT NULL DEFAULT '',
  wiki_page  TEXT NOT NULL DEFAULT '',
  raw        TEXT NOT NULL DEFAULT '',
  updated_at TEXT NOT NULL DEFAULT '',
  -- 同名技能可能跨 kind（主動技 vs 敵技）或有多個敵技模板（ES50/ES854），
  -- 以 (name, kind, src_id) 為唯一鍵，避免互相覆寫。
  UNIQUE(name, kind, src_id)
);
CREATE INDEX IF NOT EXISTS idx_skills_name   ON skills(name);
CREATE INDEX IF NOT EXISTS idx_skills_kind   ON skills(kind);
CREATE INDEX IF NOT EXISTS idx_skills_family ON skills(family);
CREATE INDEX IF NOT EXISTS idx_skills_src_id ON skills(src_id);

-- ───────────────────────── 關卡 ─────────────────────────

CREATE TABLE IF NOT EXISTS stages (
  id         INTEGER PRIMARY KEY AUTOINCREMENT,
  page       TEXT    NOT NULL,
  name       TEXT    NOT NULL,
  category   TEXT    NOT NULL DEFAULT '',
  attr       TEXT    NOT NULL DEFAULT '',
  stamina    INTEGER NOT NULL DEFAULT 0,
  battles    INTEGER NOT NULL DEFAULT 0,
  exp        INTEGER NOT NULL DEFAULT 0,
  limit_text TEXT    NOT NULL DEFAULT '',
  series     TEXT    NOT NULL DEFAULT '',
  open_record TEXT   NOT NULL DEFAULT '[]',
  rewards    TEXT    NOT NULL DEFAULT '{}',
  raw        TEXT    NOT NULL DEFAULT '',
  updated_at TEXT    NOT NULL DEFAULT '',
  UNIQUE(page, name)
);
CREATE INDEX IF NOT EXISTS idx_stages_name     ON stages(name);
CREATE INDEX IF NOT EXISTS idx_stages_category ON stages(category);
CREATE INDEX IF NOT EXISTS idx_stages_page     ON stages(page);

CREATE TABLE IF NOT EXISTS stage_waves (
  stage_id   INTEGER NOT NULL,
  idx        INTEGER NOT NULL,
  card_id    INTEGER NOT NULL DEFAULT 0,
  enemy_name TEXT    NOT NULL DEFAULT '',
  attr       TEXT    NOT NULL DEFAULT '',
  damage     TEXT    NOT NULL DEFAULT '',
  hp         TEXT    NOT NULL DEFAULT '',
  def        TEXT    NOT NULL DEFAULT '',
  cd         TEXT    NOT NULL DEFAULT '',
  coin       INTEGER NOT NULL DEFAULT 0,
  flags      TEXT    NOT NULL DEFAULT '[]',
  es_ids     TEXT    NOT NULL DEFAULT '[]',
  es_names   TEXT    NOT NULL DEFAULT '[]',
  note       TEXT    NOT NULL DEFAULT '',
  PRIMARY KEY (stage_id, idx)
) WITHOUT ROWID;

-- ───────────────────────── 標籤體系 ─────────────────────────

CREATE TABLE IF NOT EXISTS tags (
  slug        TEXT PRIMARY KEY,
  name        TEXT NOT NULL,
  kind        TEXT NOT NULL,             -- card | skill | enemy | leader | team
  family      TEXT NOT NULL DEFAULT '',
  description TEXT NOT NULL DEFAULT '',
  counters    TEXT NOT NULL DEFAULT '[]', -- JSON: [{type,value,note}]
  src         TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_tags_kind ON tags(kind);

CREATE TABLE IF NOT EXISTS card_tags (
  card_id INTEGER NOT NULL,
  tag     TEXT    NOT NULL,
  PRIMARY KEY (card_id, tag)
) WITHOUT ROWID;
CREATE INDEX IF NOT EXISTS idx_card_tags_tag ON card_tags(tag);

CREATE TABLE IF NOT EXISTS skill_tags (
  skill_id INTEGER NOT NULL,
  tag      TEXT    NOT NULL,
  PRIMARY KEY (skill_id, tag)
) WITHOUT ROWID;
CREATE INDEX IF NOT EXISTS idx_skill_tags_tag ON skill_tags(tag);

-- 別名（維基重定向），例如數字編號或俗稱指向正式名稱。
CREATE TABLE IF NOT EXISTS aliases (
  alias   TEXT PRIMARY KEY,
  kind    TEXT    NOT NULL, -- card | skill | stage
  ref_id  INTEGER NOT NULL DEFAULT 0,
  ref_key TEXT    NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_aliases_ref ON aliases(kind, ref_key);

-- ───────────────────────── 全文檢索 ─────────────────────────
-- tokens 欄位存放經 CJK bigram 斷詞後的空白分隔 token；
-- name 欄位存放原文（顯示用、亦可 match）。

CREATE VIRTUAL TABLE IF NOT EXISTS fts USING fts5(
  kind    UNINDEXED,
  ref_id  UNINDEXED,
  ref_key UNINDEXED,
  name,
  tokens
);

-- FTS5 的 UNINDEXED 欄位無法建索引，若直接 DELETE ... WHERE kind=? AND ref_id=?
-- 會逐列全表掃描（大量 upsert 時退化為 O(n²)）。改以本表記錄 rowid 供精準刪除。
CREATE TABLE IF NOT EXISTS fts_rowids (
  kind      TEXT NOT NULL,
  ref_id    INTEGER NOT NULL,
  fts_rowid INTEGER NOT NULL,
  PRIMARY KEY (kind, ref_id)
) WITHOUT ROWID;

-- ───────────────────────── 極限通關彙整（巴哈「通關隊長彙整」＋Google Sheet） ─────────────────────────
-- 資料源：巴哈神魔板 bsn=23805 的「通關隊長彙整」系列串；每串第一樓連結一份
-- Google 試算表（常多關卡共用一本，每關卡一個分頁）。主分頁逐列記錄投稿：
-- 巴哈樓層、隊長、成員、戰友、隊伍類型、註記與屬性/種族組成；另有「出場統計」
-- 分頁（卡片出場次數）。

CREATE TABLE IF NOT EXISTS extreme_threads (
  thread_id         INTEGER PRIMARY KEY,       -- 巴哈 snA
  title             TEXT    NOT NULL,
  author            TEXT    NOT NULL DEFAULT '',
  posted_at         TEXT    NOT NULL DEFAULT '',
  sheet_id          TEXT    NOT NULL DEFAULT '',
  stage_hint        TEXT    NOT NULL DEFAULT '', -- 自標題解析的關卡名（含級別）
  stage_id          INTEGER NOT NULL DEFAULT 0,  -- 對應 stages.id（0＝未解析）
  official_stage_id INTEGER NOT NULL DEFAULT 0,  -- 試算表 B 欄的遊戲關卡編號（若有）
  record_count      INTEGER NOT NULL DEFAULT 0,
  status            TEXT    NOT NULL DEFAULT '', -- ok | no_sheet | no_stage | parse_error
  error             TEXT    NOT NULL DEFAULT '',
  fetched_at        TEXT    NOT NULL DEFAULT ''
);

CREATE TABLE IF NOT EXISTS extreme_tabs (
  sheet_id          TEXT    NOT NULL,
  gid               TEXT    NOT NULL,
  name              TEXT    NOT NULL DEFAULT '',
  kind              TEXT    NOT NULL DEFAULT '', -- main | stats | other
  thread_id         INTEGER NOT NULL DEFAULT 0,
  stage_id          INTEGER NOT NULL DEFAULT 0,
  official_stage_id INTEGER NOT NULL DEFAULT 0,
  record_count      INTEGER NOT NULL DEFAULT 0,
  fetched_at        TEXT    NOT NULL DEFAULT '',
  PRIMARY KEY (sheet_id, gid)
) WITHOUT ROWID;

CREATE TABLE IF NOT EXISTS extreme_teams (
  id                INTEGER PRIMARY KEY AUTOINCREMENT,
  thread_id         INTEGER NOT NULL DEFAULT 0,
  sheet_id          TEXT    NOT NULL DEFAULT '',
  gid               TEXT    NOT NULL DEFAULT '',
  tab_name          TEXT    NOT NULL DEFAULT '',
  section           TEXT    NOT NULL DEFAULT '', -- 分頁內區段標籤（如「12月-LV10」）
  stage_id          INTEGER NOT NULL DEFAULT 0,
  official_stage_id INTEGER NOT NULL DEFAULT 0,
  floor             INTEGER NOT NULL DEFAULT 0,  -- 巴哈樓層
  leader_card_id    INTEGER NOT NULL,
  member_ids        TEXT    NOT NULL DEFAULT '[]',
  helper_card_id    INTEGER NOT NULL DEFAULT 0,
  card_count        INTEGER NOT NULL DEFAULT 0,
  time_cards        INTEGER NOT NULL DEFAULT 0,  -- 投稿標示的時光牌數（試算表 N 欄）
  team_type         TEXT    NOT NULL DEFAULT '',
  group_label       TEXT    NOT NULL DEFAULT '',
  record_type       TEXT    NOT NULL DEFAULT '',
  attr_comp         TEXT    NOT NULL DEFAULT '',
  race_comp         TEXT    NOT NULL DEFAULT '',
  note              TEXT    NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_extreme_teams_stage  ON extreme_teams(stage_id);
CREATE INDEX IF NOT EXISTS idx_extreme_teams_leader ON extreme_teams(leader_card_id);
CREATE INDEX IF NOT EXISTS idx_extreme_teams_sheet  ON extreme_teams(sheet_id, gid);

CREATE TABLE IF NOT EXISTS extreme_card_stats (
  sheet_id    TEXT    NOT NULL,
  gid         TEXT    NOT NULL,
  stage_id    INTEGER NOT NULL DEFAULT 0,
  card_id     INTEGER NOT NULL,
  appearances INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (sheet_id, gid, stage_id, card_id)
) WITHOUT ROWID;
CREATE INDEX IF NOT EXISTS idx_extreme_stats_stage ON extreme_card_stats(stage_id);

-- ───────────────────────── 巴哈社群知識（論壇文章） ─────────────────────────
-- 資料源：巴哈姆特神魔之塔哈啦板（bsn=23805）手機版列表與文章頁（第一樓）。
-- 供 Agent 檢索社群術語、遊戲技巧、玩法與隊伍類型；全文檢索以 FTS kind='forum'。
-- body 為第一樓純文字（圖片以 [圖片] 標記），body_len 為字元數；
-- 回文另存 forum_replies（見下），FTS 文件為標題＋第一樓＋回文。

CREATE TABLE IF NOT EXISTS forum_threads (
  thread_id  INTEGER PRIMARY KEY,            -- 巴哈 snA
  title      TEXT    NOT NULL,
  type       TEXT    NOT NULL DEFAULT '',    -- 討論／攻略／心得／密技／情報／閒聊…
  subboard   TEXT    NOT NULL DEFAULT '',    -- 綜合討論／攻略心得／官方情報／健檢專區…
  author     TEXT    NOT NULL DEFAULT '',
  posted_at  TEXT    NOT NULL DEFAULT '',
  gp         INTEGER NOT NULL DEFAULT 0,
  replies    INTEGER NOT NULL DEFAULT 0,
  pinned     INTEGER NOT NULL DEFAULT 0,
  body       TEXT    NOT NULL DEFAULT '',
  body_len   INTEGER NOT NULL DEFAULT 0,
  url        TEXT    NOT NULL DEFAULT '',
  fetched_at TEXT    NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_forum_threads_type   ON forum_threads(type);
CREATE INDEX IF NOT EXISTS idx_forum_threads_posted ON forum_threads(posted_at);

-- 討論串回文（樓層 >= 2）。標題含「彙整」的討論串全頁收錄（每頁 20 樓），
-- 其餘只收第一頁；通關隊長彙整的通關紀錄在回文裡，且以卡片編號記載
-- （例如「11201/54/1 排行」），搜尋時與第一樓合併成同一份 FTS 文件。
CREATE TABLE IF NOT EXISTS forum_replies (
  thread_id  INTEGER NOT NULL,             -- 巴哈 snA（forum_threads.thread_id）
  floor      INTEGER NOT NULL,             -- 樓層（第一樓為 1，回文從 2 起）
  author     TEXT    NOT NULL DEFAULT '',
  posted_at  TEXT    NOT NULL DEFAULT '',
  body       TEXT    NOT NULL DEFAULT '',
  body_len   INTEGER NOT NULL DEFAULT 0,
  fetched_at TEXT    NOT NULL DEFAULT '',
  PRIMARY KEY (thread_id, floor)
);

-- 社群術語表：由論壇文章整理出的黑話、簡稱、玩法與隊伍類型用語。
-- 以策展種子（JSON）全量匯入；aliases 為 JSON 字串陣列。
CREATE TABLE IF NOT EXISTS community_terms (
  term       TEXT PRIMARY KEY,
  category   TEXT NOT NULL DEFAULT '',
  meaning    TEXT NOT NULL DEFAULT '',
  aliases    TEXT NOT NULL DEFAULT '[]',
  examples   TEXT NOT NULL DEFAULT '',
  source     TEXT NOT NULL DEFAULT '',
  era        TEXT NOT NULL DEFAULT '',    -- 現行｜歷史｜不確定（依語料年代判斷）
  updated_at TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_community_terms_category ON community_terms(category);

-- ───────────────────────── 神魔健檢中心（checkup.tosgame.com） ─────────────────────────
-- 玩家以 UID＋遊戲內「活動驗證碼」登入後匯入的個人資料；僅存本機 SQLite。
-- token 不落庫（存使用者設定目錄），raw 保留原始 userData 以容忍欄位變動。

CREATE TABLE IF NOT EXISTS checkup_players (
  uid              INTEGER PRIMARY KEY,
  nickname         TEXT    NOT NULL DEFAULT '',
  cards_updated_at TEXT    NOT NULL DEFAULT '',
  profile_updated_at TEXT  NOT NULL DEFAULT '',
  raw              TEXT    NOT NULL DEFAULT '',
  fetched_at       TEXT    NOT NULL DEFAULT ''
);

CREATE TABLE IF NOT EXISTS checkup_bindings (
  user_id      INTEGER PRIMARY KEY,
  uid          INTEGER NOT NULL,
  token_enc    BLOB    NOT NULL,               -- AES-256-GCM(nonce||ciphertext)，金鑰由 StateKey 派生
  token_state  TEXT    NOT NULL DEFAULT 'ok',  -- ok | expired
  last_error   TEXT    NOT NULL DEFAULT '',
  bound_at     TEXT    NOT NULL,
  last_sync_at TEXT    NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_checkup_bindings_uid ON checkup_bindings(uid);

CREATE TABLE IF NOT EXISTS checkup_cards (
  uid           INTEGER NOT NULL,
  card_id       INTEGER NOT NULL,
  level         INTEGER NOT NULL DEFAULT 0,
  skill_level   INTEGER NOT NULL DEFAULT 0,
  enhance_level INTEGER NOT NULL DEFAULT 0,
  level_max     INTEGER NOT NULL DEFAULT 0,  -- 以本機 cards.max_level 判定
  star          INTEGER NOT NULL DEFAULT 0,
  attr          TEXT    NOT NULL DEFAULT '',
  race          TEXT    NOT NULL DEFAULT '',
  raw           TEXT    NOT NULL DEFAULT '',
  PRIMARY KEY (uid, card_id)
) WITHOUT ROWID;

-- 背包中的每一份卡片副本（同卡多份各自一列；idx 為遊戲內背包序、acquired_at 為取得時間）。
-- checkup_cards 仍是每種卡去重後的最佳育成快照；副本表只供張數計數與完整度展示，
-- 不參與組隊／排行查詢。
CREATE TABLE IF NOT EXISTS checkup_card_copies (
  uid           INTEGER NOT NULL,
  idx           INTEGER NOT NULL,
  card_id       INTEGER NOT NULL,
  level         INTEGER NOT NULL DEFAULT 0,
  skill_level   INTEGER NOT NULL DEFAULT 0,
  enhance_level INTEGER NOT NULL DEFAULT 0,
  acquired_at   INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (uid, idx)
) WITHOUT ROWID;
CREATE INDEX IF NOT EXISTS idx_checkup_copies_card ON checkup_card_copies(uid, card_id);

-- 隊伍技（來源：tos-tools monsterData.tsx，社群維護、每日更新；數字為官方卡號）
CREATE TABLE IF NOT EXISTS team_skills (
  card_id       INTEGER NOT NULL,
  card_name     TEXT    NOT NULL DEFAULT '',
  seq           INTEGER NOT NULL,
  description   TEXT    NOT NULL,
  activate      TEXT    NOT NULL DEFAULT '',
  skill_tags    TEXT    NOT NULL DEFAULT '',
  activate_tags TEXT    NOT NULL DEFAULT '',
  relative      TEXT    NOT NULL DEFAULT '',
  version       TEXT    NOT NULL DEFAULT '',  -- 卡片所屬資料版本（如 v2024.40）
  version_rank  INTEGER NOT NULL DEFAULT 0,   -- 版本排序鍵（檢索時現行版本優先）
  PRIMARY KEY (card_id, seq)
);
CREATE INDEX IF NOT EXISTS idx_team_skills_name ON team_skills(card_name);

-- Agent 筆記（MCP 自學習）：Agent 經工具寫入的遊戲知識、更正與使用者確認。
-- status：confirmed（使用者確認，附日期）／unverified（AI 整理，待驗證）。
-- v11 多租戶：user_id=0 表共用知識層（全體可讀、僅 admin 寫）；本地單機模式
-- 無 users 表語義，user_id=0 即唯一使用者。origin_user_id 記錄 promote 進共用層
-- 的原 owner（NULL＝原生共用，不可 demote）。
CREATE TABLE IF NOT EXISTS agent_notes (
  id         INTEGER PRIMARY KEY AUTOINCREMENT,
  kind       TEXT NOT NULL,                    -- 術語／機制／隊伍／關卡／更正／其他
  key        TEXT NOT NULL DEFAULT '',         -- 卡號、關卡名、術語、討論串編號…
  text       TEXT NOT NULL,
  source     TEXT NOT NULL DEFAULT '',         -- 出處（URL、討論串、使用者口述…）
  status     TEXT NOT NULL DEFAULT 'unverified',
  ref        TEXT NOT NULL DEFAULT '',         -- 相關卡號／關卡（逗號分隔）等結構化參照
  hits       INTEGER NOT NULL DEFAULT 0,       -- 被檢索／引用的次數
  user_id    INTEGER NOT NULL DEFAULT 0,
  origin_user_id INTEGER,
  promoted_at TEXT NOT NULL DEFAULT '',
  proposed_at TEXT NOT NULL DEFAULT '',       -- v21：使用者投稿共用層的時間（非空＝待審核）
  created_at TEXT NOT NULL DEFAULT (datetime('now')),
  updated_at TEXT NOT NULL DEFAULT (datetime('now'))
);
CREATE INDEX IF NOT EXISTS idx_agent_notes_key ON agent_notes(key);
CREATE INDEX IF NOT EXISTS idx_agent_notes_kind ON agent_notes(kind);
-- idx_agent_notes_user 於 migrate() 建立：舊庫需先補 user_id 欄位。

-- ───────────────────────── 使用者與認證（多租戶 MCP，schema v11） ─────────────────────────
-- 外鍵以 REFERENCES 宣告但不強制（未開 foreign_keys pragma）；刪除帳號由程式層
-- 在同一交易內清除 sessions／api_tokens／recovery_codes／agent_notes。
-- 邀請碼／恢復碼／token／session 一律只存雜湊（SHA-256），不存明文。

CREATE TABLE IF NOT EXISTS users (
  id            INTEGER PRIMARY KEY AUTOINCREMENT,
  username      TEXT NOT NULL UNIQUE COLLATE NOCASE,
  email         TEXT NOT NULL UNIQUE COLLATE NOCASE,
  password_hash TEXT,                          -- NULL＝僅 Discord 建帳
  discord_id    TEXT UNIQUE,
  role          TEXT NOT NULL DEFAULT 'user',  -- admin | user
  status        TEXT NOT NULL DEFAULT 'active',-- active | disabled
  created_at    TEXT NOT NULL,
  updated_at    TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS api_tokens (
  id           INTEGER PRIMARY KEY AUTOINCREMENT,
  user_id      INTEGER NOT NULL,
  name         TEXT NOT NULL,
  token_hash   TEXT NOT NULL UNIQUE,           -- SHA-256(token)
  prefix       TEXT NOT NULL,                  -- 顯示用（tos_xxxxxxxx…）
  created_at   TEXT NOT NULL,
  expires_at   TEXT,                           -- NULL＝永久；預設建立時 +90 天
  last_used_at TEXT,
  revoked_at   TEXT
);
CREATE INDEX IF NOT EXISTS idx_api_tokens_user ON api_tokens(user_id);

CREATE TABLE IF NOT EXISTS sessions (
  id_hash    TEXT PRIMARY KEY,                 -- SHA-256(cookie 值)
  user_id    INTEGER NOT NULL,
  created_at TEXT NOT NULL,
  expires_at TEXT NOT NULL,
  user_agent TEXT,
  ip         TEXT,
  last_seen_at TEXT NOT NULL DEFAULT ''        -- 最後活動（節流更新；空字串＝尚未記錄）
);
CREATE INDEX IF NOT EXISTS idx_sessions_user ON sessions(user_id);

CREATE TABLE IF NOT EXISTS invite_codes (
  id         INTEGER PRIMARY KEY AUTOINCREMENT,
  code_hash  TEXT NOT NULL UNIQUE,
  created_by INTEGER NOT NULL,
  max_uses   INTEGER NOT NULL DEFAULT 1,       -- 0＝無上限
  uses       INTEGER NOT NULL DEFAULT 0,
  last_user  INTEGER,
  note       TEXT,
  expires_at TEXT,
  created_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS recovery_codes (
  id         INTEGER PRIMARY KEY AUTOINCREMENT,
  user_id    INTEGER NOT NULL,
  code_hash  TEXT NOT NULL UNIQUE,
  created_at TEXT NOT NULL,
  used_at    TEXT
);
CREATE INDEX IF NOT EXISTS idx_recovery_codes_user ON recovery_codes(user_id);

CREATE TABLE IF NOT EXISTS usage_daily (
  user_id   INTEGER NOT NULL,
  day       TEXT NOT NULL,                     -- YYYY-MM-DD（Asia/Singapore）
  mcp_calls INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (user_id, day)
) WITHOUT ROWID;

CREATE TABLE IF NOT EXISTS usage_ip_daily (
  ip_hash TEXT NOT NULL,                       -- HMAC-SHA256(金鑰, IP)，不存明文
  day     TEXT NOT NULL,
  calls   INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (ip_hash, day)
) WITHOUT ROWID;

CREATE TABLE IF NOT EXISTS passkeys (
  id                INTEGER PRIMARY KEY AUTOINCREMENT,
  user_id           INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  name              TEXT NOT NULL DEFAULT '',
  credential_id     BLOB NOT NULL UNIQUE,
  public_key        BLOB NOT NULL,
  attestation_type  TEXT NOT NULL DEFAULT '',
  transport         TEXT NOT NULL DEFAULT '',  -- 逗號分隔 WebAuthn transports
  flags_json        TEXT NOT NULL DEFAULT '{}',
  authenticator_json TEXT NOT NULL DEFAULT '{}',
  credential_json   TEXT NOT NULL DEFAULT '{}',
  created_at        TEXT NOT NULL,
  last_used_at      TEXT NOT NULL DEFAULT ''
);

CREATE INDEX IF NOT EXISTS idx_passkeys_user ON passkeys(user_id);

CREATE TABLE IF NOT EXISTS user_logs (
  id         INTEGER PRIMARY KEY AUTOINCREMENT,
  user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  ts         TEXT NOT NULL,                    -- RFC3339 UTC
  kind       TEXT NOT NULL,                    -- mcp | auth | passkey | token | account | admin
  action     TEXT NOT NULL,                    -- 工具名或操作名
  detail     TEXT NOT NULL DEFAULT '',
  ip         TEXT NOT NULL DEFAULT '',
  user_agent TEXT NOT NULL DEFAULT '',
  status     TEXT NOT NULL DEFAULT 'ok',       -- ok | err | denied
  latency_ms INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_user_logs_user_id ON user_logs(user_id, id DESC);
CREATE INDEX IF NOT EXISTS idx_user_logs_id ON user_logs(id DESC);
-- idx_agent_notes_user 於 migrate() 建立：舊庫需先補 user_id 欄位。

-- ───────────────────── 官方遊戲資料（gameAsset 第二來源） ─────────────────────
-- 來源：神魔之塔客戶端 gameAsset 表（loginConfigs → gameAsset 索引 → base64＋ChaCha20）。
-- 只保存「每列原文」與每表狀態；欄位具名解析延遲到 internal/official/columns.go。
-- 不建 typed 鏡像、不寫 cards／skills／stages、不進 FTS／tags／aliases。
-- 授權：解密後內容只留在本機 DB 與 data/（.gitignore 已排除），不隨 tos-seed 散布、不進 git。

CREATE TABLE IF NOT EXISTS official_config (
  key        TEXT PRIMARY KEY,                 -- version／version_key／source_url／index_sha256／asset_key_fp
  value      TEXT NOT NULL DEFAULT '',         -- 及 import_status（importing|ok|partial|failed）／imported_at
  updated_at TEXT NOT NULL DEFAULT ''          -- ／fetched_at／last_error／last_error_at；時間為 UTC RFC3339
);

CREATE TABLE IF NOT EXISTS official_tables (
  table_name TEXT PRIMARY KEY,                 -- gameAsset 索引鍵（monsters、normalSkills、patchInfo@android…）
  kind       TEXT NOT NULL DEFAULT 'table',    -- table＝遊戲資料表；asset＝資源索引（patchInfo@*）
  rows       INTEGER NOT NULL DEFAULT 0,       -- data[] 列數（下載時與索引 rows 核對）
  bytes      INTEGER NOT NULL DEFAULT 0,       -- 解密後明文位元組數
  checksum   INTEGER NOT NULL DEFAULT 0,       -- 索引 checksum（實測＝下載原文 base64 的 CRC32；下載後強制重算驗證）
  sha256     TEXT    NOT NULL DEFAULT '',      -- 解密後明文 SHA-256（重寫與未變判準）
  version    TEXT    NOT NULL DEFAULT '',      -- 最後一次確認內容的遊戲版本（如 2026.701）
  fetched_at TEXT    NOT NULL DEFAULT '',      -- 最後一次實際下載完成（或確認空表／排除）的時間
  skipped_at TEXT    NOT NULL DEFAULT '',      -- 最後一次 checksum 未變而未下載的時間
  last_error TEXT    NOT NULL DEFAULT '',      -- 最近一次單表失敗訊息（成功後清空；供 official status 顯示）
  state      TEXT    NOT NULL DEFAULT 'ok',    -- ok＝已入庫；empty＝索引 rows=0；excluded＝刻意排除
                                               -- （patchInfo@ios）；missing＝上次有、本次索引已無；failed＝最近一次失敗
  index_rows INTEGER NOT NULL DEFAULT -1       -- 本次索引宣告的 rows（-1＝未知；與 rows 不同即為索引列數漂移）
);

CREATE TABLE IF NOT EXISTS official_assets (
  table_name TEXT    NOT NULL,                 -- 對應 official_tables.table_name
  idx        INTEGER NOT NULL,                 -- data[] 內序（0-based）
  row_id     INTEGER NOT NULL DEFAULT 0,       -- 已知表抽出的數字主鍵（未知表為 0）
  data       TEXT    NOT NULL DEFAULT '',      -- 原始列文字：管線表為「|」串、物件表為 JSON 原文
  PRIMARY KEY (table_name, idx)
) WITHOUT ROWID;

CREATE INDEX IF NOT EXISTS idx_official_assets_row_id ON official_assets(table_name, row_id);

CREATE TABLE IF NOT EXISTS official_diff_runs (
  id               INTEGER PRIMARY KEY AUTOINCREMENT,
  started_at       TEXT NOT NULL DEFAULT '',
  finished_at      TEXT NOT NULL DEFAULT '',
  official_version TEXT NOT NULL DEFAULT '',
  wiki_stamp       TEXT NOT NULL DEFAULT '',   -- 比對當下 cards.updated_at 最大值
  cards_checked    INTEGER NOT NULL DEFAULT 0, -- 兩邊都有的卡數（實際逐欄比對）
  official_cards   INTEGER NOT NULL DEFAULT 0,
  wiki_cards       INTEGER NOT NULL DEFAULT 0,
  errors           INTEGER NOT NULL DEFAULT 0, -- 數值／結構不一致
  infos            INTEGER NOT NULL DEFAULT 0, -- 覆蓋缺口等僅供參考
  status           TEXT NOT NULL DEFAULT '',   -- ok | error
  last_error       TEXT NOT NULL DEFAULT ''
);

CREATE TABLE IF NOT EXISTS official_diffs (
  run_id         INTEGER NOT NULL,
  entity         TEXT NOT NULL,                -- card | evolution | skill_cd
  entity_id      TEXT NOT NULL,                -- 卡號（字串）
  field          TEXT NOT NULL,                -- star／cost／hp_max／evo_to／min_cd…
  severity       TEXT NOT NULL,                -- error | info
  official_value TEXT NOT NULL DEFAULT '',
  wiki_value     TEXT NOT NULL DEFAULT '',
  note           TEXT NOT NULL DEFAULT '',
  PRIMARY KEY (run_id, entity, entity_id, field)
) WITHOUT ROWID;

-- ───────────────────── Admin Console（schema v19） ─────────────────────
-- 全部為新增表；既有表的 5 個新欄位（users.plan／users.daily_quota_override／
-- users.admin_note／user_logs.token_id／api_tokens.last_ip）由 db.go 的
-- columnMigrations 補（SQLite 沒有 ADD COLUMN IF NOT EXISTS）。
-- 本庫未開 foreign_keys pragma，ON DELETE CASCADE 不會執行；刪帳時由
-- DeleteAccount 的程式層清理清單一併刪除 notifications。

CREATE TABLE IF NOT EXISTS notifications (
  id         INTEGER PRIMARY KEY AUTOINCREMENT,
  user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  kind       TEXT NOT NULL,              -- quota | recovery | account | announcement
  title      TEXT NOT NULL,
  body       TEXT NOT NULL DEFAULT '',
  link       TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL,
  read_at    TEXT
);
CREATE INDEX IF NOT EXISTS idx_notifications_user ON notifications(user_id, read_at, id DESC);

CREATE TABLE IF NOT EXISTS security_events (
  hour     TEXT NOT NULL,                -- YYYY-MM-DDTHH（SGT，逐小時聚合防灌爆）
  kind     TEXT NOT NULL,                -- ipblock | login_fail_unknown | ratelimit_denied
  ip       TEXT NOT NULL,
  count    INTEGER NOT NULL DEFAULT 0,
  first_ts TEXT NOT NULL,
  last_ts  TEXT NOT NULL,
  PRIMARY KEY (hour, kind, ip)
) WITHOUT ROWID;
-- 認證前事件沒有 user_id，寫不進 user_logs（user_id NOT NULL 且有 EXISTS 守衛）；
-- 匿名封鎖／未知帳號登入失敗一律進這張聚合表，再由告警引擎讀取。
-- 保留 90 天（每日與 PruneUsageBefore 同一 job 清除）。

CREATE TABLE IF NOT EXISTS alert_rules (
  key        TEXT PRIMARY KEY,           -- cron_refresh_failed | login_fail_spike | register_spike | quota_90 | healthz_fail
  enabled    INTEGER NOT NULL DEFAULT 1,
  threshold  INTEGER NOT NULL DEFAULT 0, -- 依規則語義（次數／百分比／秒）
  window_sec INTEGER NOT NULL DEFAULT 600,
  cooldown_sec INTEGER NOT NULL DEFAULT 1800,
  updated_at TEXT NOT NULL DEFAULT ''
);

CREATE TABLE IF NOT EXISTS alert_events (
  id         INTEGER PRIMARY KEY AUTOINCREMENT,
  rule_key   TEXT NOT NULL,
  dedupe_key TEXT NOT NULL DEFAULT '',
  fired_at   TEXT NOT NULL,
  detail     TEXT NOT NULL DEFAULT '',
  delivered  INTEGER NOT NULL DEFAULT 0,
  error      TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_alert_events_time ON alert_events(fired_at, id DESC);

CREATE TABLE IF NOT EXISTS ip_blocks (
  id         INTEGER PRIMARY KEY AUTOINCREMENT,
  cidr       TEXT NOT NULL UNIQUE,       -- 單 IP 或 CIDR（v4/v6）
  reason     TEXT NOT NULL DEFAULT '',
  created_by INTEGER NOT NULL,
  created_at TEXT NOT NULL,
  until      TEXT,                       -- NULL=永久
  revoked_at TEXT
);

CREATE TABLE IF NOT EXISTS audit_digests (
  day         TEXT PRIMARY KEY,          -- YYYY-MM-DD（SGT）
  rows        INTEGER NOT NULL,
  first_id    INTEGER NOT NULL,
  last_id     INTEGER NOT NULL,
  digest      TEXT NOT NULL,             -- SHA-256 hex
  prev_digest TEXT NOT NULL DEFAULT '',
  created_at  TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS chat_feedback (
  id               INTEGER PRIMARY KEY AUTOINCREMENT,
  ts               TEXT NOT NULL,
  user_id          INTEGER NOT NULL DEFAULT 0,   -- 0=匿名
  conversation_id  TEXT NOT NULL DEFAULT '',
  rating           INTEGER NOT NULL,             -- +1 | -1
  reason           TEXT NOT NULL DEFAULT '',     -- wrong | outdated | incomplete | format | other
  note             TEXT NOT NULL DEFAULT '',     -- ≤200 字，使用者可選填
  question_excerpt TEXT NOT NULL DEFAULT '',     -- ≤200 字
  tools            TEXT NOT NULL DEFAULT '',     -- 逗號分隔工具名
  turn_ms          INTEGER NOT NULL DEFAULT 0,
  visitor_ip_hash  TEXT NOT NULL DEFAULT '',     -- HMAC-SHA256(IP_HASH_KEY, IP)；不存原文
  logged_in        INTEGER NOT NULL DEFAULT 0,
  reviewed_at      TEXT,
  review_note      TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_chat_feedback_time ON chat_feedback(ts, id DESC);
CREATE INDEX IF NOT EXISTS idx_chat_feedback_rating ON chat_feedback(rating, ts);

CREATE TABLE IF NOT EXISTS chat_questions (
  day     TEXT NOT NULL,                 -- SGT
  hash    TEXT NOT NULL,                 -- SHA-256(正規化問題)
  excerpt TEXT NOT NULL,                 -- 前 80 字（遮罩 UID/暱稱樣式）
  count   INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (day, hash)
) WITHOUT ROWID;

-- 設定種子：只在缺鍵時寫入（管理員調整後重開資料庫不會被覆寫）。
INSERT OR IGNORE INTO meta(key, value) VALUES
  ('plan.free.daily', '200'),
  ('plan.pro.daily', '3000'),
  ('alert.enabled', '1');
