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
