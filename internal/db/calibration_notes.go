package db

// BaselineNoteResult 回報預置通用攻略筆記的寫入統計。
type BaselineNoteResult struct {
	Total   int `json:"total"`
	Written int `json:"written"`
}

// BaselineKnowledgeNotes 回傳經系統校準與使用者確認的首批高價值共用筆記（user_id=0）。
func BaselineKnowledgeNotes() []AgentNote {
	const src = "系統校正共識 2026-12-12"
	return []AgentNote{
		{
			Kind:   "機制",
			Key:    "兩相消耗",
			Source: src,
			Status: "confirmed",
			Ref:    "11307,11308",
			Text:   "兩相消耗／敵攻消耗屬於機制殺而非反饋傷害，傳統減傷與意志皆無效；反饋／垂死反饋才可用防反饋／硬減傷／迴避／意志應對。解兩相消耗目前須帶「敵技減傷至 0」（如 #11307 淨世聖恩 ‧ 伊登與尼德霍格「聖果永祭」）或「無視兩相消耗」（如 #11308 生滅沉疴 ‧ 尼德霍格與伊登「百毒腐鱗」／「腐果聖祭」）。",
		},
		{
			Kind:   "機制",
			Key:    "毒蝕聖果",
			Source: src,
			Status: "confirmed",
			Ref:    "11307,11308",
			Text:   "毒蝕聖果與不朽聖果屬聖果與毒龍版本高額護盾敵技；目前僅 #11307（淨世聖恩 ‧ 伊登與尼德霍格）與 #11308（生滅沉疴 ‧ 尼德霍格與伊登）隊伍技可於其擔任隊長時讓全隊無視「不朽聖果」及「毒蝕聖果」敵技。",
		},
		{
			Kind:   "機制",
			Key:    "加護符石盾",
			Source: src,
			Status: "confirmed",
			Ref:    "11307,11308,11334",
			Text:   "面對加護符石盾（blessing-rune-shield）須依靠主動技或隊伍技（如將符石「添加為／附加為／轉化為／掉落」為加護符石）穩定補珠，並避免攜帶會引爆／移除加護珠的技能，或改以「無視加乘及敵人技能」傷害硬解。",
		},
		{
			Kind:   "組隊",
			Key:    "隊伍技條件閘門",
			Source: src,
			Status: "confirmed",
			Ref:    "11307,11308",
			Text:   "組隊與替換隊員時必須逐條核對 team_skills.activate 與技能發動條件（雙隊長同名、純色／純種族、指定【系列】或指定隊員）。例如 #11307（光/神）與 #11308（木/龍）雖可戰前形態切換，但切形態會改變屬性與種族，若誤放進純種族或純屬性隊伍會導致條件閘門失效。",
		},
		{
			Kind:   "系統",
			Key:    "龍刻武裝",
			Source: src,
			Status: "confirmed",
			Text:   "龍刻武裝同時包含「脈動技能（開龍刻發動）」與「武裝常駐能力（進場生效，含開局減 CD、三圍加成、無視特定盾）」。查卡片或解盾時應核對 tos_get_card.dragonware 與 tos_search(kind=dragonware)；注意開啟龍刻脈動仍視同消除鎖定符石（每粒 -10% 攻）。",
		},
		{
			Kind:   "關卡",
			Key:    "雙血與隨機波次",
			Source: src,
			Status: "confirmed",
			Text:   "關卡波次標記「雙血」代表同一名敵人的第 2 條血量（須連貫應對或留二動），不是額外一波；標記「隨機」代表該層從多個候選敵人中抽出 1 隻登場，並非多敵同場，避免過度重複攜帶只為應對單隻候選的專屬對策。",
		},
		{
			Kind:   "機制",
			Key:    "起結有序與場景技",
			Source: src,
			Status: "confirmed",
			Text:   "起結有序（紅綠燈）須嚴格依指定位置起手及停珠，否則建議攜帶無視起結有序（ignore-start-end）角色或對應時光牌。有場景技能的關卡需從 stage briefing 的 scene_skills（與 {{關卡數據注釋}}）一併核對全場常駐限制。",
		},
		{
			Kind:   "時光牌",
			Key:    "時光牌編制規則",
			Source: src,
			Status: "confirmed",
			Text:   "每隊僅能裝備 1 張時光牌（最高 3★、不佔隊員格）；全圖鑑共 68 張（含第 68 張《永生的盡頭》與補齊「自身增加 1 EP」標籤的《高舉的聖槍》），所有數值與 FP 消耗皆以 Lv.5 滿等為準，選牌時須確認自身／成員的觸發條件。",
		},
	}
}

// SeedBaselineNotes 冪等寫入共用記憶庫（user_id=0）的預設高價值戰術與機制筆記。
func (d *DB) SeedBaselineNotes() (BaselineNoteResult, error) {
	notes := BaselineKnowledgeNotes()
	res := BaselineNoteResult{Total: len(notes)}
	for _, n := range notes {
		if _, err := d.SaveAgentNote(n); err != nil {
			return res, err
		}
		res.Written++
	}
	return res, nil
}
