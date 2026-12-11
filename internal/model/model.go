// Package model 定義神魔之塔攻略系統的核心資料結構。
// 這些結構是爬蟲（寫入）、資料庫層（儲存）與查詢工具（讀出）之間的共同契約。
package model

// Card 是一張召喚獸卡片（對應維基 Template:<編號> 的 {{召喚獸}} 資料）。
type Card struct {
	ID       int    `json:"id"`     // 卡片編號（1..9999、8xxx 等）
	Name     string `json:"name"`   // 卡片名稱
	Attr     string `json:"attr"`   // 屬性：水/火/木/光/暗/無
	Race     string `json:"race"`   // 種族：人類/獸類/妖精類/龍類/神族/魔族/機械族/…
	Star     int    `json:"star"`   // 稀有度（星數）
	Cost     int    `json:"cost"`   // 隊伍空間
	Series   string `json:"series"` // 系列
	MaxLevel int    `json:"max_level"`

	// 三圍：min = 初始（stats0），max = 滿等（statsMax）
	HPMin  int `json:"hp_min,omitempty"`
	ATKMin int `json:"atk_min,omitempty"`
	RECMin int `json:"rec_min,omitempty"`
	HPMax  int `json:"hp_max,omitempty"`
	ATKMax int `json:"atk_max,omitempty"`
	RECMax int `json:"rec_max,omitempty"`

	ActiveSkill  string `json:"active_skill,omitempty"`  // 主動技能名稱
	ActiveSkill2 string `json:"active_skill2,omitempty"` // 第二主動技（雙技能卡；skill2=變身 時為空）
	LeaderSkill  string `json:"leader_skill,omitempty"`  // 隊長技能名稱

	// 作為敵人登場時的技能與基礎數值（維基 dskill / turn / def 參數）
	EnemySkill string `json:"enemy_skill,omitempty"`
	EnemyCD    int    `json:"enemy_cd,omitempty"`
	EnemyDef   int    `json:"enemy_def,omitempty"`

	EvoFrom int    `json:"evo_from,omitempty"` // 進化前編號（維基 evofrom；缺時由 evo_to 反推）
	EvoTo   int    `json:"evo_to,omitempty"`   // 進化後編號（0=無）
	Source  string `json:"source,omitempty"`   // 取得方式（已正規化純文字）

	TransformTo int    `json:"transform_to,omitempty"` // 變身目標卡 id（維基 change）
	MergeTo     int    `json:"merge_to,omitempty"`     // 合體結果卡 id（維基 mergeto）
	MergeFrom   string `json:"merge_from,omitempty"`   // 合體參與者卡 id 清單（維基 mergefrom，JSON）

	// 以下為 JSON 欄位（保留原始結構以利再解析）
	EvoMaterials string `json:"evo_materials,omitempty"` // 進化素材卡片編號清單
	SourceStages string `json:"source_stages,omitempty"` // 卡片會出現的關卡頁面清單
	Refine       string `json:"refine,omitempty"`        // 昇華資料 [{level,effect,cost}]

	WikiPage  string `json:"wiki_page,omitempty"` // 來源模板頁（Template:001）
	Raw       string `json:"raw,omitempty"`       // 原始參數 JSON（除錯/再解析用）
	UpdatedAt string `json:"updated_at,omitempty"`

	Tags []string `json:"tags,omitempty"` // 功能標籤（英文 slug），由 parser 引擎產生
}

// Skill 是技能：主動技 / 隊長技 / 敵人技能 / 隊伍技能 / 龍刻技能。
type Skill struct {
	ID      int64  `json:"id"`
	Name    string `json:"name"`
	Kind    string `json:"kind"`              // active | leader | enemy | team | dragoncore | other
	Subtype string `json:"subtype,omitempty"` // 維基 type 參數（skill/charge/…），保留原始值

	Effect string `json:"effect"`           // 效果文字（已正規化）
	Detail string `json:"detail,omitempty"` // 敵技的詳細說明（維基 detail 參數）

	MaxCD int `json:"max_cd,omitempty"` // 技能最大 CD（初始）
	MinCD int `json:"min_cd,omitempty"` // 技能最小 CD（練滿）
	MaxEP int `json:"max_ep,omitempty"` // EP 制技能初始 EP
	MinEP int `json:"min_ep,omitempty"` // EP 制技能最低 EP

	Icon   string `json:"icon,omitempty"`   // 敵技圖示檔名
	Family string `json:"family,omitempty"` // 敵技家族（維基 link 參數，如「屬性符石盾」）

	SrcID string `json:"src_id,omitempty"` // 敵技的維基數字 id（關卡 es= 對應此值）
	// Refs 是關聯資料的 JSON：主動技為持有卡片 ["001","002"]；
	// 隊長技/隊伍技為適用卡片編號；其他型別依 kind 定義。
	Refs string `json:"refs,omitempty"`

	WikiPage  string `json:"wiki_page,omitempty"`
	Raw       string `json:"raw,omitempty"`
	UpdatedAt string `json:"updated_at,omitempty"`

	Tags []string `json:"tags,omitempty"`
}

// Stage 是一個關卡頁面中的一個子關卡（同一頁面可有多個子關卡，如地獄級 + Extra）。
type Stage struct {
	ID       int64  `json:"id"`
	Page     string `json:"page"`     // 維基頁面標題
	Name     string `json:"name"`     // 子關卡名稱（如「誓言的重量 地獄級」）
	Category string `json:"category"` // 關卡分類（地獄級/夢魘級/雙週/公會任務/…）
	Attr     string `json:"attr,omitempty"`
	Stamina  int    `json:"stamina,omitempty"`
	Battles  int    `json:"battles,omitempty"` // 層數
	Exp      int    `json:"exp,omitempty"`

	LimitText string `json:"limit_text,omitempty"` // 入場限制文字（原始）
	Series    string `json:"series,omitempty"`     // 系列關卡名稱

	OpenRecord string `json:"open_record,omitempty"` // JSON：開放時間記錄 [{label,start,end}]
	Rewards    string `json:"rewards,omitempty"`     // JSON：通關獎勵與成就

	Raw       string `json:"raw,omitempty"`
	UpdatedAt string `json:"updated_at,omitempty"`

	Waves []Wave `json:"waves,omitempty"`
}

// Wave 是關卡中的一波敵人。
type Wave struct {
	Idx       int      `json:"idx"`
	Round     string   `json:"round,omitempty"`   // 關卡回合／層數（如 "1"、"2-1"、"2-2"、"1-3"）
	CardID    int      `json:"card_id,omitempty"` // 敵人所屬卡片編號（可能為 0）
	EnemyName string   `json:"enemy_name,omitempty"`
	Attr      string   `json:"attr,omitempty"`
	Damage    string   `json:"damage,omitempty"` // 攻擊力（保留文字，可能含特殊標記）
	HP        string   `json:"hp,omitempty"`
	Def       string   `json:"def,omitempty"`
	CD        string   `json:"cd,omitempty"`
	Coin      int      `json:"coin,omitempty"`
	Flags     []string `json:"flags,omitempty"`    // 如 雙血/隨機/掉落
	ESIDs     []string `json:"es_ids,omitempty"`   // 敵技維基 id（字串保留前導零）
	ESNames   []string `json:"es_names,omitempty"` // 爬取時解析出的敵技名稱
	Note      string   `json:"note,omitempty"`
}

// Tag 是標籤定義（分類體系的一列）。
// Slug 一律小寫英文 kebab-case；來自維基家族、尚無英文對應者可直接用中文名作 slug。
type Tag struct {
	Slug        string    `json:"slug"`
	Name        string    `json:"name"`                  // 中文顯示名
	Kind        string    `json:"kind"`                  // card | skill | enemy | leader | team
	Family      string    `json:"family,omitempty"`      // 所屬家族（可選）
	Description string    `json:"description,omitempty"` // 一句話定義
	Counters    []Counter `json:"counters,omitempty"`    // kind=enemy 時的破解手段
	Src         string    `json:"src,omitempty"`         // wiki | builtin | heuristic
}

// Counter 描述一種破解手段。
type Counter struct {
	Type  string `json:"type"`  // card_tag（可用卡片標籤）| strategy（策略）
	Value string `json:"value"` // card_tag 時為標籤 slug；strategy 時為策略文字
	Note  string `json:"note,omitempty"`
}
