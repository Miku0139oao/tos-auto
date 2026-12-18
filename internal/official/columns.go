package official

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// ColumnsVersion 是欄位映射對應的資料版本；遊戲改版後需以 dump.cs／反組譯重新核對。
// 目前映射由 2026.701 客戶端的 ObjectParser 還原，並以實測資料（monsters 5222 列、
// 每列 85 欄）驗證。
const ColumnsVersion = "2026.701"

// 管線表（data[] 為「|」分隔字串）的欄位名稱，索引即欄位位置。
// monsters 的技能欄位是 14（normalSkillId）、47（normalSkillId2）、83（extraNormalSkillIds）；
// 46 是 monsterLabel（S1/P19 等標籤）、82 是 illustrators（畫師 ID），不可當技能 ID。
var pipeColumns = map[string][]string{
	"monsters": {
		"monsterId", "seriesId", "skip2", "racialType", "attribute", "star", "skip6",
		"size", "width", "height", "maxLevel", "expType", "attackDuration",
		"leaderSkillId", "normalSkillId", "baseMergeExp", "incMergeExp", "baseSellCoin",
		"incSellCoin", "baseKillCoin", "incKillCoin", "skip21", "minCardHP", "maxCardHP",
		"minCardAttack", "maxCardAttack", "minCardRecover", "maxCardRecover",
		"minEnemyHP", "incEnemyHP", "minEnemyAttack", "incEnemyAttack", "minEnemyDefense",
		"incEnemyDefense", "skip34", "skip35", "skip36", "skip37", "skip38", "skip39",
		"shadowOffsetX", "shadowOffsetY", "shadowType", "versionRelease", "groupId",
		"skip45", "monsterLabel", "normalSkillId2", "cardBgmId", "isMultiSkillOption",
		"skip50", "swapMonsterId", "skip52", "skip53", "hpBonus", "atkBonus",
		"recoverBonus", "skip57", "mp", "mpChargeType", "mpChargeValue", "arenaSkillId",
		"isArenaAttackTeam", "isArenaDefenseTeam", "stackableType", "extractableSoul",
		"monsterBgmId", "frameType", "series_V17_Id", "bonus", "characteristics",
		"advanceLevelType", "advanceMaterialExchangeType", "mergeSkillExp",
		"mergeSkillExpBonus", "mergeSkillExpBonusMonsterIds", "monsterCategoryType",
		"skip77", "skinBaseMonsterId", "alternateCurrencyItemId", "alternateCurrencyQuantity",
		"CardDrawType", "illustrators", "extraNormalSkillIds", "extraLeaderSkillIds",
	},
	"normalSkills": {
		"skillId", "minCoolDown", "maxCoolDown", "maxLevel", "skillTypeValue",
		"minMpCost", "maxMpCost",
	},
	"combinedNormalSkills": {
		"skillId", "baseMonsterId", "minLevel", "type", "typeValues", "normalSkillId",
		"version",
	},
	"teamSkills": {
		"skillId", "conditionType", "conditionInfo", "uniqueSkillId", "version",
	},
	"monsterEvolve": {
		"monsterId", "targetMonsterId", "materialMonsterIds", "unknown3", "unknown4",
	},
	"monsterBondingInfo": {
		"monsterId", "index", "bondingMonsterId", "bondingRequirement", "soulSkillType",
		"value0", "value1", "value2", "value3",
	},
	"dragonList": {
		"feverId", "skip1", "rare", "skip3", "raceLimitDefault", "elementLimitDefault",
		"skip6", "charLimitDefault", "skip8", "feverType", "chargeType", "skip11",
		"skip12", "skillType0", "skillValue0", "skillType1", "skillValue1",
		"skillType2", "skillValue2", "skillType3", "skillValue3", "skillType4",
		"skillValue4", "skip23", "skip24", "skip25", "skip26", "feverSubType",
		"monsterLimit", "specialCraftType", "extraAttackUp", "extraRecoverUp",
		"extraHpUp", "skillType5", "skillValue5", "isCrossover", "textureId",
		"isRuneTypeConversionAllowed", "elementLimits", "raceLimits",
		"characteristicLimits", "versionRelease",
	},
}

// Columns 回傳管線表的欄位名稱；未知或物件表回 nil。
func Columns(table string) []string {
	cols, ok := pipeColumns[table]
	if !ok {
		return nil
	}
	return cols
}

// RowValue 是單列的延遲正規化結果。管線表的值一律保留字串原文；
// JSON 物件表保留原始型別（json.Number／string／bool／array／object）。
type RowValue struct {
	Fields      map[string]any
	Raw         string
	DecodeError string // 非空＝欄數不符或 JSON 解析失敗，不臆測內容
}

// DecodeRow 依表型態解析單列：
//   - 管線表：依 Columns 切欄；欄數不符回 raw＋DecodeError（不臆測）。
//   - 物件表（列為 JSON 物件）：解為具名欄位。
func DecodeRow(table, raw string) (RowValue, error) {
	cols := Columns(table)
	if cols != nil {
		parts := strings.Split(raw, "|")
		rv := RowValue{Raw: raw}
		if len(parts) != len(cols) {
			rv.Fields = map[string]any{"raw": raw}
			rv.DecodeError = fmt.Sprintf("欄數 %d != %d", len(parts), len(cols))
			return rv, nil
		}
		rv.Fields = make(map[string]any, len(cols))
		for i, name := range cols {
			rv.Fields[name] = parts[i]
		}
		return rv, nil
	}
	trimmed := bytes.TrimSpace([]byte(raw))
	if len(trimmed) > 0 && trimmed[0] == '{' {
		dec := json.NewDecoder(bytes.NewReader(trimmed))
		dec.UseNumber()
		var obj map[string]any
		if err := dec.Decode(&obj); err != nil {
			return RowValue{Raw: raw, Fields: map[string]any{"raw": raw}, DecodeError: err.Error()}, nil
		}
		return RowValue{Fields: obj, Raw: raw}, nil
	}
	return RowValue{Raw: raw, Fields: map[string]any{"raw": raw}}, nil
}

// RowID 抽出該表的數字主鍵（未知表或非數字鍵回 0）：
// 管線表取第一欄；monsterEvolutionInfo 取 monsterId；monsterRefine 取 monsterIds[0]；
// 物件表另支援 id／questId 的數字字串。
func RowID(table, raw string) int64 {
	if cols := Columns(table); cols != nil {
		parts := strings.Split(raw, "|")
		if len(parts) == 0 {
			return 0
		}
		return parseInt64(parts[0])
	}
	switch table {
	case "monsterEvolutionInfo":
		return jsonNumberField(raw, "monsterId")
	case "monsterRefine":
		return jsonNumberField(raw, "monsterIds", 0)
	case "questInfo":
		return jsonNumberField(raw, "questId")
	}
	if id := jsonNumberField(raw, "monsterId"); id != 0 {
		return id
	}
	return jsonNumberField(raw, "id")
}

func parseInt64(s string) int64 {
	n, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	if err != nil {
		return 0
	}
	return n
}

func jsonNumberField(raw, key string, elem ...int) int64 {
	trimmed := bytes.TrimSpace([]byte(raw))
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return 0
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.UseNumber()
	var obj map[string]any
	if err := dec.Decode(&obj); err != nil {
		return 0
	}
	v, ok := obj[key]
	if !ok {
		return 0
	}
	if len(elem) > 0 {
		arr, ok := v.([]any)
		if !ok || len(arr) <= elem[0] {
			return 0
		}
		v = arr[elem[0]]
	}
	switch x := v.(type) {
	case json.Number:
		n, _ := strconv.ParseInt(x.String(), 10, 64)
		return n
	case string:
		return parseInt64(x)
	case float64:
		return int64(x)
	}
	return 0
}

// AttrName 將官方屬性代碼轉為 wiki 字串：1水 2火 3木 4光 5暗；其餘回空字串。
func AttrName(code int) string {
	switch code {
	case 1:
		return "水"
	case 2:
		return "火"
	case 3:
		return "木"
	case 4:
		return "光"
	case 5:
		return "暗"
	}
	return ""
}

// RaceName 將官方種族代碼轉為 wiki 字串。0（無）與 9（素材）僅標記不比對。
func RaceName(code int) string {
	switch code {
	case 1:
		return "人類"
	case 2:
		return "獸類"
	case 3:
		return "妖精類"
	case 4:
		return "龍類"
	case 5:
		return "神族"
	case 6:
		return "進化素材"
	case 7:
		return "強化素材"
	case 8:
		return "魔族"
	case 9:
		return "素材"
	case 10:
		return "機械族"
	}
	return ""
}

// IsAssetTable 判斷索引表是否為資源索引（patchInfo@*），而非遊戲資料表。
func IsAssetTable(name string) bool {
	return strings.HasPrefix(name, "patchInfo@")
}
