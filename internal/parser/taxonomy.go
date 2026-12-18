package parser

import (
	"strings"

	"github.com/Miku0139oao/tos-auto/internal/model"
)

// EnemyFamily 描述一個敵技家族（taxonomy 的 A–E 分組）。
//
// 判定優先序（依維基研究結論）：技能 name（權威）> wiki link 家族頁 > effect/detail 關鍵字。
// Keywords/AntiKeywords 以正規化（去空白與引號）後的子字串比對。
type EnemyFamily struct {
	Slug     string   // 英文 kebab-case slug
	Name     string   // 中文家族名（與維基 link/name 用語一致）
	Group    string   // A 防禦盾類 / B 珠害類 / C 版面類 / D 控制類 / E 特殊類
	Mechanic string   // 一句話機制
	Keywords []string // name 命中關鍵字
	Anti     []string // name 含任一即不屬於此家族
	Links    []string // 維基 link= 家族頁名稱
	Counters []model.Counter
}

// maxDetectedFamilies 是單一敵技最多回報的家族數（組合模板以「 ‧ 」串接多技能）。
// 實測最長的組合模板有 8 個家族，上限取 10 以免尾端家族被靜默丟棄。
const maxDetectedFamilies = 10

// EnemyFamilies 是敵技家族登錄表（依 Group A–E 排序）。
// 條目整理自 10,042 個敵技模板的實抓統計與 tos-tools 官方功能標籤詞彙。
var EnemyFamilies = []EnemyFamily{
	// ───────────────────── A. 防禦／減傷盾類 ─────────────────────
	{
		Slug: "enhanced-shield", Name: "強化盾", Group: "A",
		Mechanic: "只受強化符石的攻擊傷害，非強化攻擊傷害減至 1",
		Keywords: []string{"強化盾", "強化防禦盾", "強化三屬", "強化四屬", "強化五屬", "強化拼圖"},
		Links:    []string{"強化盾"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "ignore-enhanced-shield", Note: "無視強化盾"},
			{Type: "card_tag", Value: "rune-enhance", Note: "製造強化符石"},
			{Type: "strategy", Value: "帶轉化強化珠的卡覆蓋整版；或用無視強化盾卡直接輸出"},
		},
	},
	{
		Slug: "enhanced-break", Name: "強化突破", Group: "A",
		Mechanic: "強化盾上位技，需明文「無視『強化突破』敵技」才可穿透（待驗證）",
		Keywords: []string{"強化突破"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "ignore-enhanced-break", Note: "無視強化突破"},
			{Type: "strategy", Value: "以大量強化珠＋高倍率硬打，或直傷破；一般無視強化盾不足以穿透（推測）"},
		},
	},
	{
		Slug: "attr-rune-shield", Name: "屬性符石盾", Group: "A",
		Mechanic: "消除一組 ≥4 粒指定屬性符石後，該屬性的攻擊傷害無效（只計消除符石）",
		Keywords: []string{"符石盾", "屬性符石"},
		Anti:     []string{"反首消", "首消", "組數", "全消"},
		Links:    []string{"屬性符石盾", "水符石盾", "火符石盾", "木符石盾", "光符石盾", "暗符石盾", "心符石盾", "屬性符石防禦盾", "4+屬性符石防禦盾"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "direct-damage", Note: "直傷繞過符石條件"},
			{Type: "card_tag", Value: "fixed-board", Note: "固定版面控制每屬 <4 粒"},
			{Type: "card_tag", Value: "ignore-accumulated-rune-shield", Note: "累積型可用無視累積符石盾"},
			{Type: "strategy", Value: "該屬性每組只消 ≤3 粒，或改用其他屬性/兼具輸出；避免大量消珠的龍刻脈動"},
		},
	},
	{
		Slug: "spec-attr-shield", Name: "指定屬性盾（多屬盾）", Group: "A",
		Mechanic: "必須同時消除指定的 2–5 種屬性符石才造成傷害；每缺一種敵人回復 10% HP",
		Keywords: []string{"二屬盾", "三屬盾", "四屬盾", "五屬盾", "光暗盾", "隨機三屬", "隨機四屬"},
		Links:    []string{"三屬盾", "五屬盾", "指定符石盾", "光暗盾"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "ignore-two-attr-shield", Note: "無視二屬盾"},
			{Type: "card_tag", Value: "ignore-three-attr-shield", Note: "無視三屬盾"},
			{Type: "card_tag", Value: "ignore-four-attr-shield", Note: "無視四屬盾"},
			{Type: "card_tag", Value: "ignore-five-attr-shield", Note: "無視五屬盾"},
			{Type: "card_tag", Value: "board-five-attr-heart", Note: "五屬心版面一步到位"},
			{Type: "card_tag", Value: "board-five-attr", Note: "五屬版面"},
			{Type: "strategy", Value: "固定版面或排珠湊齊指定屬性；隨機型每回合可能變，優先速殺"},
		},
	},
	{
		Slug: "first-clear-all-shield", Name: "全消盾（首消全屬性盾）", Group: "A",
		Mechanic: "首批消除必須消盡版面上所有指定屬性符石，否則傷害無效",
		Keywords: []string{"首消全水", "首消全火", "首消全木", "首消全光", "首消全暗", "首消全心", "首消水符石盾", "首消火符石盾", "首消木符石盾", "首消光符石盾", "首消暗符石盾", "首消心符石盾", "全消盾"},
		Anti:     []string{"反"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "ignore-full-first-clear-shield", Note: "無視全首消盾"},
			{Type: "card_tag", Value: "ignore-first-clear-full-board-shield", Note: "無視首消全版盾"},
			{Type: "card_tag", Value: "fixed-board", Note: "固定版面直接排好"},
			{Type: "strategy", Value: "只計首批：先數清指定屬性珠量再排路線；固定版面一步到位"},
		},
	},
	{
		Slug: "puzzle-shield", Name: "拼圖盾（指定形狀盾）", Group: "A",
		Mechanic: "需以指定形狀（6~7 顆）填滿版面上的框（可超出框），否則傷害減至 1",
		Keywords: []string{"拼圖盾", "指定形狀盾", "板塊拼圖"},
		Links:    []string{"拼圖盾", "符石形狀相同"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "ignore-puzzle-shield", Note: "無視拼圖盾"},
			{Type: "card_tag", Value: "fixed-board", Note: "固定版面配合框形"},
			{Type: "card_tag", Value: "free-arrange", Note: "排珠手動拼框"},
			{Type: "card_tag", Value: "move-time-extend", Note: "延長轉珠時間"},
			{Type: "strategy", Value: "先看清框形與位置再排；來不及用無視拼圖盾收尾；剋屬/強化拼圖需同時滿足屬性與強化"},
		},
	},
	{
		Slug: "letter-shape-shield", Name: "十字／L字／T字盾", Group: "A",
		Mechanic: "需消除指定形狀的 ≥N 組符石才造成傷害",
		Keywords: []string{"十字盾", "L字盾", "T字盾", "【十】字盾", "【T】字盾", "【L】字盾", "【一】字盾", "【｜】字盾"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "ignore-cross-shield", Note: "無視十字盾"},
			{Type: "card_tag", Value: "ignore-l-shield", Note: "無視L字盾"},
			{Type: "card_tag", Value: "ignore-t-shield", Note: "無視T字盾"},
			{Type: "card_tag", Value: "free-arrange", Note: "排珠湊形狀"},
			{Type: "strategy", Value: "注意組數與相連判定；固定版面可預排形狀"},
		},
	},
	{
		Slug: "number-shield", Name: "粒數／數字盾", Group: "A",
		Mechanic: "首消必須剛好／至少／至多 N 粒符石（或數屬各 N 粒），否則傷害無效",
		Keywords: []string{"數字盾", "粒數盾", "顆符石盾", "首消指定符石盾", "首消≤", "首消≥", "符石追擊盾", "粒數相等"},
		Anti:     []string{"組", "Combo", "法印"},
		Links:    []string{"數字盾"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "ignore-number-shield", Note: "無視數字盾"},
			{Type: "card_tag", Value: "free-arrange", Note: "排珠精算粒數"},
			{Type: "strategy", Value: "排珠時精算每組粒數；粒數相等盾需各屬性粒數相同；追擊型未達標會被追打"},
		},
	},
	{
		Slug: "combo-shield", Name: "Combo盾", Group: "A",
		Mechanic: "首消 Combo 需達 N（或區間）才造成傷害；追擊變體未達標敵人追加攻擊",
		Keywords: []string{"Combo盾", "Combo追擊", "Combo突破", "Combo上限", "Combo或以上", "Combo或以下", "隨機Combo"},
		Links:    []string{"Combo盾", "指定Combo或以上盾", "指定Combo或以下盾", "隨機Combo盾"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "ignore-fixed-combo-shield", Note: "無視固定連擊盾"},
			{Type: "card_tag", Value: "add-combo", Note: "增加 Combo"},
			{Type: "card_tag", Value: "add-ex-combo", Note: "增加 Ex.Combo"},
			{Type: "strategy", Value: "排珠拉高 Combo；上限型（≤N）反而要壓低 Combo；追擊型未達標先補血/減傷"},
		},
	},
	{
		Slug: "equal-combo-shield", Name: "連擊相等盾", Group: "A",
		Mechanic: "各指定屬性的消除組數必須相等（全程維持）",
		Keywords: []string{"連擊相等盾", "組數相等"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "ignore-equal-combo-shield", Note: "無視連擊相等盾"},
			{Type: "card_tag", Value: "free-arrange", Note: "排珠控制組數"},
			{Type: "strategy", Value: "排珠讓每種屬性組數相等；固定版面最好先算好"},
		},
	},
	{
		Slug: "combo-seal", Name: "連擊法印", Group: "A",
		Mechanic: "指定 Combo 區間被封印，需維持／避開該 Combo（細節待驗證）",
		Keywords: []string{"連擊法印", "Combo法印"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "ignore-combo-seal", Note: "無視連擊法印"},
			{Type: "card_tag", Value: "add-combo", Note: "加減 Combo 調節"},
			{Type: "strategy", Value: "確認封印區間後用加/減 Combo 卡調節；或無視法印卡"},
		},
	},
	{
		Slug: "attack-count-shield", Name: "攻擊次數盾", Group: "A",
		Mechanic: "需累積 N 次攻擊命中才可造成傷害（或每 N 次循環）",
		Keywords: []string{"擊盾", "攻擊次數盾"},
		Anti:     []string{"拼圖", "擊碎", "打擊", "追擊"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "ignore-attack-count-shield", Note: "無視攻擊次數盾"},
			{Type: "card_tag", Value: "extra-hit-self", Note: "自身追打快速累積"},
			{Type: "card_tag", Value: "extra-hit-team", Note: "全隊追打"},
			{Type: "card_tag", Value: "extra-hit-five", Note: "五屬追打"},
			{Type: "strategy", Value: "用追打/連擊型卡快速累積次數；注意次數是否跨回合重置"},
		},
	},
	{
		Slug: "first-kill-shield", Name: "首殺盾", Group: "A",
		Mechanic: "必須先擊斃此敵人，才能對其他敵人造成傷害",
		Keywords: []string{"首殺盾", "首殺"},
		Links:    []string{"首殺盾"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "ignore-first-kill-shield", Note: "無視首殺盾"},
			{Type: "card_tag", Value: "direct-damage", Note: "直傷先秒"},
			{Type: "strategy", Value: "單體高傷或直傷先集火此敵人；未擊斃前其他敵人傷害=1"},
		},
	},
	{
		Slug: "pre-attack-shield", Name: "攻前盾", Group: "A",
		Mechanic: "敵人第一次攻擊前我方任何傷害=1；CD0 首攻後解除",
		Keywords: []string{"攻前盾"},
		Links:    []string{"攻前盾"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "ignore-pre-attack-shield", Note: "無視攻前盾"},
			{Type: "card_tag", Value: "damage-reduction", Note: "先開減傷撐首攻"},
			{Type: "card_tag", Value: "undying", Note: "意志撐過"},
			{Type: "strategy", Value: "首回合防守（減傷/意志/迴避），等敵人先攻後再爆發"},
		},
	},
	{
		Slug: "technique-resistance", Name: "技傷抗性", Group: "A",
		Mechanic: "敵人對主動技能／隊長技來源的傷害有抗性（機制待驗證）",
		Keywords: []string{"主動減傷", "隊長減傷", "技傷抗性", "技能傷害抗性"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "ignore-damage-reduction-resistance", Note: "無視減傷抗性"},
			{Type: "card_tag", Value: "ignore-enemy-damage-reduction", Note: "無視敵身減傷"},
			{Type: "card_tag", Value: "direct-damage", Note: "直傷"},
			{Type: "strategy", Value: "改用不受抗性的傷害來源（直傷/寄生/溢補）"},
		},
	},
	{
		Slug: "counter-attr-shield", Name: "剋屬盾", Group: "A",
		Mechanic: "以被剋／剋制屬性的攻擊無效（需換屬性）",
		Keywords: []string{"剋屬盾", "剋屬攻擊無效"},
		Links:    []string{"剋屬"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "counter-relation-change", Note: "無視/改變屬性相剋"},
			{Type: "card_tag", Value: "attack-convert-attribute", Note: "攻擊轉屬"},
			{Type: "strategy", Value: "換非剋制屬性的輸出；或帶無視相剋/攻擊轉屬卡"},
		},
	},
	{
		Slug: "overheal-shield", Name: "溢補盾", Group: "A",
		Mechanic: "只有溢補（回復溢出）轉化的攻擊才造成傷害，其餘傷害=1",
		Keywords: []string{"溢補盾", "溢補", "回復溢出"},
		Links:    []string{"溢補盾"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "overheal-attack", Note: "溢補攻擊"},
			{Type: "card_tag", Value: "recovery-up", Note: "提高回復力"},
			{Type: "card_tag", Value: "heal", Note: "回血覆蓋"},
			{Type: "strategy", Value: "高回復隊伍＋溢補轉攻；一般爆發無效"},
		},
	},
	{
		Slug: "resistance-stack-shield", Name: "0%抗性盾", Group: "A",
		Mechanic: "起始 0% 抗性，每消除 1 組指定符石增加 50% 抗性（需控珠）",
		Keywords: []string{"抗性盾", "%抗性", "％抗性"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "ignore-damage-reduction-resistance", Note: "無視減傷抗性"},
			{Type: "strategy", Value: "控制消除組數壓低抗性再爆發；或無視抗性卡"},
		},
	},
	{
		Slug: "protection-shield", Name: "凝護盾", Group: "A",
		Mechanic: "敵人帶 X% 減傷，達成【括號條件】（首消組數/累積粒數/板塊拼圖）後解除（2024+，推測）",
		Keywords: []string{"凝護"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "fixed-board", Note: "固定版面達成條件"},
			{Type: "card_tag", Value: "free-arrange", Note: "排珠達成條件"},
			{Type: "strategy", Value: "先讀【條件】再決定排珠目標；條件未達前傷害大幅降低"},
		},
	},
	{
		Slug: "enemy-damage-reduction-state", Name: "敵方減傷狀態（含減傷99%／100%減傷狀態）", Group: "A",
		Mechanic: "敵人身上附帶固定或限定回合的高比例減傷狀態（如 3 回減傷 99%、減傷 90%、100% 減傷狀態遞減），大幅壓低所受傷害",
		Keywords: []string{"減傷99%", "減傷98%", "減傷95%", "減傷90%", "減傷80%", "減傷75%", "減傷70%", "減傷60%", "減傷50%", "100%減傷盾", "減傷狀態", "敵人減少99%所受傷害", "敵人所受傷害減至"},
		Anti:     []string{"弱攻", "啟動", "抗性盾"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "ignore-enemy-damage-reduction", Note: "無視減傷狀態／無視敵身減傷"},
			{Type: "card_tag", Value: "damage-up", Note: "高火力直接硬打"},
			{Type: "strategy", Value: "開「無視減傷狀態／無視敵人減傷」技能穿透；若為有限回合（如 3 回減傷 99%）可先撐過回合再爆發，或隊伍火力夠高時直接硬打"},
		},
	},
	{
		Slug: "startup-defense-shield", Name: "啟動防禦盾", Group: "A",
		Mechanic: "每回合發動主動技能次數愈多（組合技能作 2 次計算），敵人減傷愈高，達 3 次時完全免傷（目前正式關卡尚未使用，類似機制為我方狀態欄負面減益）",
		Keywords: []string{"啟動盾", "啟動防禦盾"},
		Links:    []string{"啟動防禦盾"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "ignore-enemy-damage-reduction", Note: "無視敵身減傷"},
			{Type: "strategy", Value: "控制單回合開主動技次數少於 3 次，改靠隊長技、常駐效果或平砍輸出（目前正式關卡尚無此敵技實裝）"},
		},
	},
	{
		Slug: "absolute-domain", Name: "絕對領域", Group: "A",
		Mechanic: "高血量／絕對防護型敵技（2025+，機制待驗證）",
		Keywords: []string{"絕對領域", "億護盾", "億盾"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "damage-up", Note: "高倍率爆發"},
			{Type: "card_tag", Value: "direct-damage", Note: "直傷"},
			{Type: "strategy", Value: "機制未完全文件化：以最高倍率爆發＋直傷測試，避免長線作戰"},
		},
	},
	{
		Slug: "enemy-invincible", Name: "無敵（攻擊傷害無效）", Group: "A",
		Mechanic: "敵人處於無敵狀態，所有普通攻擊與主動技能傷害皆無效，通常需撐過指定回合或滿足條件後解除",
		Keywords: []string{"無敵", "攻擊傷害無效", "不會受到任何傷害"},
		Links:    []string{"無敵"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "damage-reduction", Note: "減傷撐過無敵回合"},
			{Type: "card_tag", Value: "hard-reduction", Note: "硬減傷撐過回合"},
			{Type: "card_tag", Value: "undying", Note: "意志"},
			{Type: "card_tag", Value: "dodge", Note: "迴避"},
			{Type: "strategy", Value: "無敵期間任何攻擊、直傷與無視減傷皆無效，防守撐過回合或待機制解除"},
		},
	},
	{
		Slug: "enemy-regen-eternal", Name: "即效永生／無限回復／復甦", Group: "A",
		Mechanic: "敵人每回合或受到非致命攻擊時完全回復生命力（新版稱「即效永生」，舊版為「無限回復／攻後復甦／引爆復甦」）",
		Keywords: []string{"即效永生", "無限回復", "攻後復甦", "移除復甦", "引爆復甦", "滅木-1顆恢復", "滅水恢復", "滅木恢復", "滅光恢復", "滅暗恢復", "滅心恢復"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "ignore-instant-eternal", Note: "無視即效永生（新版「即效永生」對策）"},
			{Type: "card_tag", Value: "damage-up", Note: "極高爆發一擊秒殺"},
			{Type: "card_tag", Value: "direct-damage", Note: "超高直傷單回擊殺"},
			{Type: "card_tag", Value: "execute", Note: "斬殺（生命門檻即殺）"},
			{Type: "card_tag", Value: "delay", Note: "延遲控制"},
			{Type: "strategy", Value: "新版寫作「即效永生」、舊版為「無限回復／攻後復甦／引爆復甦」；未單回致命即回滿血，需超高爆發一擊秒殺或帶「無視即效永生」"},
		},
	},
	{
		Slug: "family-defense", Name: "種族／屬性防禦", Group: "A",
		Mechanic: "對特定種族或屬性來源的傷害大幅減免；「屬性外」=該屬性以外全部減免",
		Keywords: []string{"防禦", "獸外", "龍外", "神外", "魔外", "妖外", "機外", "人外", "木外", "火外", "光外", "暗外", "水外", "同屬防禦", "屬性外防禦"},
		Anti:     []string{"強化防禦", "防禦地型", "啟動防禦盾", "%盾", "％盾", "%】", "％】", "晶硬化", "屬性符石防禦"},
		Links:    []string{"屬性外防禦盾", "防禦某些種族的攻擊傷害"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "ignore-enemy-damage-reduction", Note: "無視敵身減傷"},
			{Type: "card_tag", Value: "defense-break", Note: "破防（無視防禦）"},
			{Type: "card_tag", Value: "enemy-defense-down", Note: "敵方減防（裝甲破壞；若敵具無法控制則無效）"},
			{Type: "strategy", Value: "改用不被防禦的種族/屬性輸出（如「獸外防禦」→ 用獸隊）"},
		},
	},
	{
		Slug: "race-hunter", Name: "獵殺（種族剋制）", Group: "A",
		Mechanic: "對指定種族的傷害倍率（獵人/獵獸/獵龍…，銅銀金為強度級）",
		Keywords: []string{"倍獵", "獵人", "獵獸", "獵龍", "獵妖", "獵神", "獵魔", "獵機", "獵3種", "獵4種", "獵5種", "獵6種", "獵【", "剋制", "剋水", "剋火", "剋木", "剋光", "剋暗"},
		Links:    []string{"隊伍剋制 ‧ 攻 ‧ 屬性"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "damage-reduction", Note: "減傷扛倍率"},
			{Type: "card_tag", Value: "undying", Note: "意志"},
			{Type: "card_tag", Value: "dodge", Note: "迴避"},
			{Type: "strategy", Value: "避開被獵種族成員；速殺；高血線"},
		},
	},
	{
		Slug: "attack-type-shield", Name: "攻盾（屬性／種族攻擊盾）", Group: "A",
		Mechanic: "只受特定屬性／種族成員的攻擊傷害（推測）",
		Keywords: []string{"攻盾"},
		Counters: []model.Counter{
			{Type: "strategy", Value: "統一屬性/種族隊（如火攻盾用火隊）；機制待驗證"},
		},
	},

	// ───────────────────── B. 持續傷害／珠害類 ─────────────────────
	{
		Slug: "poison", Name: "中毒", Group: "B",
		Mechanic: "每回合扣除我方總生命力 X%，直至敵人死亡",
		Keywords: []string{"中毒"},
		Links:    []string{"中毒"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "poison-protect", Note: "防毒"},
			{Type: "card_tag", Value: "heal", Note: "回血抵銷"},
			{Type: "card_tag", Value: "lifesteal", Note: "吸血維持血線"},
			{Type: "strategy", Value: "速殺縮短回合；高回復隊硬扛；防毒為最穩"},
		},
	},
	{
		Slug: "hp-drain", Name: "百分比扣血", Group: "B",
		Mechanic: "每回合按我方最大生命 X% 扣血，無視所有減傷與意志",
		Keywords: []string{"百分比扣血", "扣血", "越扣越強"},
		Links:    []string{"百分比扣血", "心珠攻擊 ‧ 百分比扣血", "指定生命以下 ‧ 百分比扣血", "攻後扣血"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "hard-reduction", Note: "硬減傷（明文可擋%扣血）"},
			{Type: "card_tag", Value: "heal", Note: "回血維持"},
			{Type: "card_tag", Value: "damage-up", Note: "速殺"},
			{Type: "strategy", Value: "普通減傷與意志無效，只有硬減傷可擋；速殺或高回復維持"},
		},
	},
	{
		Slug: "reducible-hp-drain", Name: "可減傷百分比攻擊（如嗜血狂刀）", Group: "B",
		Mechanic: "發動攻擊時按召喚師生命力 N% 造成傷害，但明文標示「受減傷或增傷效果影響」（不同於無視減傷的百分比扣血）",
		Keywords: []string{"嗜血狂刀", "受減傷或增傷效果影響"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "damage-reduction", Note: "一般比例減傷即有效"},
			{Type: "card_tag", Value: "hard-reduction", Note: "硬減傷"},
			{Type: "card_tag", Value: "undying", Note: "意志"},
			{Type: "card_tag", Value: "heal", Note: "回血補回"},
			{Type: "strategy", Value: "開一般減傷、意志或高回復即可減免此百分比傷害；但注意敵方自身增傷（如越戰越強）也會同步放大該傷害"},
		},
	},
	{
		Slug: "burning", Name: "燃燒符石", Group: "B",
		Mechanic: "觸碰被燃燒的位置即扣總生命 X%；可為縱向/橫向/軌跡燃燒",
		Keywords: []string{"燃燒"},
		Links:    []string{"燃燒符石"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "ignore-burning", Note: "無視燃燒"},
			{Type: "card_tag", Value: "free-arrange", Note: "排珠避開"},
			{Type: "card_tag", Value: "heal", Note: "回血"},
			{Type: "strategy", Value: "排路線避開燃燒格；軌跡燃燒需預判；高回復扛"},
		},
	},
	{
		Slug: "weathered", Name: "風化符石", Group: "B",
		Mechanic: "每回合移動前隨機風化 N 粒；觸碰即停止移動並扣固定傷害",
		Keywords: []string{"風化"},
		Links:    []string{"風化符石"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "weathered-rune-handle", Note: "風化符石處理（轉化/消除）"},
			{Type: "card_tag", Value: "free-arrange", Note: "排珠避開"},
			{Type: "strategy", Value: "路線避開風化珠；用處理卡清掉；死亡後風化不消失（部分）"},
		},
	},
	{
		Slug: "electrified", Name: "電擊符石", Group: "B",
		Mechanic: "移動前電擊 N 粒；未消除電擊符石 → 該回合傷害=0；觸碰即停止移動",
		Keywords: []string{"電擊"},
		Links:    []string{"電擊符石"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "ignore-electrified-rune", Note: "無視電擊"},
			{Type: "card_tag", Value: "electrified-rune-handle", Note: "電擊符石處理"},
			{Type: "strategy", Value: "優先消除電擊珠；預留路線；處理卡清珠"},
		},
	},
	{
		Slug: "petrified", Name: "石化符石", Group: "B",
		Mechanic: "移動前石化 N 粒；消除石化符石四側 1 格可解除",
		Keywords: []string{"石化"},
		Links:    []string{"石化符石"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "petrified-rune-handle", Note: "石化符石處理"},
			{Type: "card_tag", Value: "free-arrange", Note: "排珠解石化"},
			{Type: "strategy", Value: "消石化珠四側 1 格解除；淺眠型需 N 倍傷害打醒（推測）"},
		},
	},
	{
		Slug: "frozen", Name: "凍結／冰封符石", Group: "B",
		Mechanic: "冰封符石 N 回合不可消除；亦有凍結圍城、雪花形冰封",
		Keywords: []string{"凍結", "冰封"},
		Links:    []string{"凍結符石", "冰封"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "frozen-rune-handle", Note: "凍結符石處理"},
			{Type: "card_tag", Value: "fixed-board", Note: "固定版面覆蓋"},
			{Type: "strategy", Value: "排珠繞開冰封格；等回合解除；用處理卡清"},
		},
	},
	{
		Slug: "condensed", Name: "凝結符石", Group: "B",
		Mechanic: "凝結符石需特殊消除方式（2024+，待驗證）",
		Keywords: []string{"凝結"},
		Links:    []string{"凝結符石"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "condensed-rune-handle", Note: "凝結符石處理"},
			{Type: "strategy", Value: "用處理卡清除；機制待驗證"},
		},
	},
	{
		Slug: "sticky", Name: "黏附／黏腐", Group: "B",
		Mechanic: "黏附位置一經觸碰即停止移動；黏腐=黏附＋腐蝕複合（推測）",
		Keywords: []string{"黏附", "黏腐"},
		Links:    []string{"黏附"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "ignore-sticky-corrode", Note: "無視黏腐"},
			{Type: "card_tag", Value: "free-arrange", Note: "排珠避開"},
			{Type: "strategy", Value: "避開黏附格、縮短路徑；斜轉規劃"},
		},
	},
	{
		Slug: "locked", Name: "鎖定符石", Group: "B",
		Mechanic: "每回合鎖定場上某屬性；每消除 1 粒鎖定符石全隊攻擊力 −10%（龍刻脈動視同消除）",
		Keywords: []string{"鎖定"},
		Links:    []string{"鎖定符石", "符石鎖定", "鎖定心符石"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "fixed-board", Note: "固定版面重排"},
			{Type: "card_tag", Value: "free-arrange", Note: "排珠控制消珠數"},
			{Type: "strategy", Value: "控制鎖定珠消除量；注意龍刻脈動視同消除；帶高倍率抵銷減攻"},
		},
	},
	{
		Slug: "weakened", Name: "弱化符石", Group: "B",
		Mechanic: "符石被弱化（效果降低）或弱化鎖定，消除受懲罰",
		Keywords: []string{"弱化"},
		Links:    []string{"弱化符石"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "weakened-rune-handle", Note: "弱化符石處理"},
			{Type: "card_tag", Value: "free-arrange", Note: "排珠避開"},
			{Type: "strategy", Value: "優先轉化/清除弱化珠；遞減型每回減少 5 顆"},
		},
	},
	{
		Slug: "blood-rune", Name: "化血符石", Group: "B",
		Mechanic: "消除化血符石會扣除我方生命（待驗證）",
		Keywords: []string{"化血"},
		Links:    []string{"化血符石"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "blood-rune-handle", Note: "化血符石處理"},
			{Type: "card_tag", Value: "free-arrange", Note: "排珠避開"},
			{Type: "strategy", Value: "轉化/移除化血珠；血線低時避免消到"},
		},
	},
	{
		Slug: "evil-rune", Name: "邪惡符石", Group: "B",
		Mechanic: "觸碰／消除邪惡符石受罰（2025+，待驗證）",
		Keywords: []string{"邪惡"},
		Links:    []string{"邪惡符石"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "ignore-evil-rune", Note: "無視邪惡符石"},
			{Type: "card_tag", Value: "free-arrange", Note: "排珠避開"},
			{Type: "strategy", Value: "避開邪惡符石；機制待驗證"},
		},
	},
	{
		Slug: "blood-pierce-rune", Name: "刺血符石", Group: "B",
		Mechanic: "消除或被刺血符石傷害（2025+，待驗證）",
		Keywords: []string{"刺血"},
		Links:    []string{"刺血符石"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "ignore-blood-pierce-rune", Note: "無視刺血符石"},
			{Type: "card_tag", Value: "free-arrange", Note: "排珠避開"},
			{Type: "strategy", Value: "避開刺血符石；機制待驗證"},
		},
	},
	{
		Slug: "bomb-rune", Name: "爆破炸彈符石", Group: "B",
		Mechanic: "符石附炸彈，引爆／消除時造成大量固定傷害",
		Keywords: []string{"炸彈"},
		Links:    []string{"爆破炸彈"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "bomb-rune-handle", Note: "爆破炸彈處理"},
			{Type: "card_tag", Value: "direct-damage", Note: "直傷先擊殺"},
			{Type: "strategy", Value: "引爆/清除炸彈珠；用直傷先殺敵人避免累積"},
		},
	},
	{
		Slug: "foam-rune", Name: "泡沫符石", Group: "B",
		Mechanic: "泡沫化符石（待驗證）",
		Keywords: []string{"泡沫"},
		Links:    []string{"泡沫符石"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "foam-rune-handle", Note: "泡沫符石處理"},
			{Type: "strategy", Value: "用處理卡清除；機制待驗證"},
		},
	},
	{
		Slug: "cracked-board", Name: "碎裂", Group: "B",
		Mechanic: "版面位置碎裂不可使用，需還原",
		Keywords: []string{"碎裂"},
		Links:    []string{"碎裂"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "crack-restore", Note: "碎裂還原"},
			{Type: "card_tag", Value: "fixed-board", Note: "固定版面覆蓋"},
			{Type: "strategy", Value: "還原碎裂或固定版面；避免使用碎裂格"},
		},
	},
	{
		Slug: "hidden-rune", Name: "隱藏符石／軌跡隱藏", Group: "B",
		Mechanic: "符石屬性被隱藏（需記憶／顯示）；軌跡隱藏為移動路徑隱藏",
		Keywords: []string{"隱藏"},
		Links:    []string{"隱藏符石"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "fixed-board", Note: "固定版面重建已知版面"},
			{Type: "strategy", Value: "記住珠位；固定版面/顯示類卡；軌跡隱藏影響路線規劃"},
		},
	},
	{
		Slug: "question-rune", Name: "問號符石／虛偽符石", Group: "B",
		Mechanic: "隨機掉落隱藏屬性符石（上限 3 顆）；虛偽符石顯示假屬性",
		Keywords: []string{"問號", "虛偽"},
		Links:    []string{"問號符石", "虛偽符石"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "fixed-board", Note: "固定版面覆蓋"},
			{Type: "card_tag", Value: "blackwhite-restore", Note: "部分還原"},
			{Type: "strategy", Value: "固定版面一步到位；隱藏上限 3 顆，注意心珠/兼屬稀釋"},
		},
	},
	{
		Slug: "blackwhite-rune", Name: "黑白符石", Group: "B",
		Mechanic: "符石全部變黑白（屬性不可辨）",
		Keywords: []string{"黑白"},
		Links:    []string{"黑白符石"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "blackwhite-restore", Note: "黑白還原"},
			{Type: "card_tag", Value: "fixed-board", Note: "固定版面覆蓋"},
			{Type: "strategy", Value: "還原黑白或固定版面；否則靠記憶"},
		},
	},
	{
		Slug: "corroded-rune", Name: "腐蝕", Group: "B",
		Mechanic: "腐蝕符石／位置，觸碰或滯留受罰（待驗證）",
		Keywords: []string{"腐蝕", "腐化"},
		Links:    []string{"腐蝕"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "ignore-corrosion", Note: "無視腐化"},
			{Type: "card_tag", Value: "free-arrange", Note: "排珠避開"},
			{Type: "strategy", Value: "排路線避開腐蝕軌跡"},
		},
	},
	{
		Slug: "miasma", Name: "瘴氣／瘴霧", Group: "B",
		Mechanic: "瘴氣格會持續傷害；可輪轉位置",
		Keywords: []string{"瘴氣", "瘴霧"},
		Links:    []string{"瘴氣"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "ignore-miasma", Note: "無視瘴氣"},
			{Type: "card_tag", Value: "free-arrange", Note: "排珠避開"},
			{Type: "strategy", Value: "避開瘴氣格；注意輪轉節奏"},
		},
	},
	{
		Slug: "fog-board", Name: "霧化", Group: "B",
		Mechanic: "符石霧化（待驗證：可能無法辨識/不可消除）",
		Keywords: []string{"霧化"},
		Links:    []string{"霧化"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "fixed-board", Note: "固定版面覆蓋"},
			{Type: "strategy", Value: "機制待驗證；以固定版面/還原類卡應對"},
		},
	},
	{
		Slug: "board-obstacle", Name: "版面障礙（墨汁／咖啡遮蔽）", Group: "B",
		Mechanic: "敵人噴發墨汁或咖啡等視覺／操作障礙遮蔽版面符石",
		Keywords: []string{"墨汁", "咖啡噴發"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "fixed-board", Note: "固定版面覆蓋"},
			{Type: "card_tag", Value: "free-arrange", Note: "排珠配合記憶"},
			{Type: "strategy", Value: "記憶原有珠位後轉珠，或開固定版面直接覆蓋版面"},
		},
	},

	// ───────────────────── C. 版面／屬性轉換類 ─────────────────────
	{
		Slug: "rune-conversion", Name: "轉換符石", Group: "C",
		Mechanic: "敵人定期把符石轉成指定／相剋屬性；含攻後轉、每回轉、橫縱輪轉",
		Keywords: []string{"轉換符石", "轉化符石", "轉水", "轉火", "轉木", "轉光", "轉暗", "轉心", "輪轉", "附神族符石", "附魔族符石", "附人類符石", "附獸類符石", "附龍類符石", "附妖精類符石", "附機械族符石"},
		Links:    []string{"轉換符石", "冰火轉化"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "fixed-board", Note: "固定版面直接覆蓋"},
			{Type: "card_tag", Value: "restore-board", Note: "還原版面"},
			{Type: "card_tag", Value: "rune-convert", Note: "轉珠卡修正屬性"},
			{Type: "strategy", Value: "固版/轉珠覆蓋敵人的轉化；攻後轉/每回轉會反覆干擾"},
		},
	},
	{
		Slug: "board-copy", Name: "複印", Group: "C",
		Mechanic: "複製我方版面狀態或複製某角落符石（待驗證）",
		Keywords: []string{"複印", "複製"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "fixed-board", Note: "固定版面覆蓋"},
			{Type: "strategy", Value: "以固定版面覆蓋；機制待驗證"},
		},
	},
	{
		Slug: "illusion", Name: "移形換影（含迷惑／幻變／幻界）", Group: "C",
		Mechanic: "符石外觀被偽裝或與實際屬性不一致（迷惑符石／移形換影），或幻界把某區域轉為特定屬性",
		Keywords: []string{"迷惑符石", "無法看透符石", "偽裝成", "幻變", "幻界", "移形換影", "幻化", "眩惑"},
		Links:    []string{"移形換影", "幻變"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "ignore-shadow-shift", Note: "無視／解除移形換影"},
			{Type: "card_tag", Value: "fixed-board", Note: "固定版面"},
			{Type: "card_tag", Value: "restore-board", Note: "還原版面"},
			{Type: "strategy", Value: "記住真實屬性或帶無視移形換影／固定版面重建"},
		},
	},
	{
		Slug: "siege", Name: "圍城（含全版強制單屬掉落）", Group: "C",
		Mechanic: "版面全數轉為或強制掉落單一指定屬性（含圍城、全版引爆掉單屬珠、凍結／隱藏圍城）",
		Keywords: []string{"圍城", "全版引爆掉"},
		Links:    []string{"圍城"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "fixed-board", Note: "固定版面覆蓋"},
			{Type: "card_tag", Value: "restore-board", Note: "還原版面"},
			{Type: "strategy", Value: "固版覆蓋全版轉；圍城常與禁消配套，注意輸出屬性"},
		},
	},
	{
		Slug: "rune-ban", Name: "禁消", Group: "C",
		Mechanic: "指定屬性符石不可消除",
		Keywords: []string{"禁消", "禁咒"},
		Links:    []string{"禁消"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "ignore-rune-ban", Note: "無視符石禁消"},
			{Type: "card_tag", Value: "attr-share-water", Note: "兼具輸出"},
			{Type: "card_tag", Value: "attr-share-fire", Note: "兼具輸出"},
			{Type: "card_tag", Value: "attr-share-earth", Note: "兼具輸出"},
			{Type: "card_tag", Value: "attr-share-light", Note: "兼具輸出"},
			{Type: "card_tag", Value: "attr-share-dark", Note: "兼具輸出"},
			{Type: "card_tag", Value: "attr-share-heart", Note: "兼具輸出"},
			{Type: "strategy", Value: "改用其他屬性輸出或兼屬；固定版面調整"},
		},
	},
	{
		Slug: "first-clear-only", Name: "只能首消", Group: "C",
		Mechanic: "只有首批消除有效，其後消除無效（4 回等）",
		Keywords: []string{"只能首消"},
		Links:    []string{"只能首消"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "ignore-first-clear-only", Note: "無視只能首消符石"},
			{Type: "card_tag", Value: "free-arrange", Note: "排珠一次到位"},
			{Type: "strategy", Value: "算好再放，一次首消完成；固版直接排"},
		},
	},
	{
		Slug: "drop-lock", Name: "掉落限制", Group: "C",
		Mechanic: "特定符石不再掉落（五消不掉強化等）",
		Keywords: []string{"沒有符石掉落", "不掉強化", "掉落限制", "禁珠掉落", "掉落0%"},
		Links:    []string{"沒有符石掉落"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "rune-convert", Note: "轉珠補足被禁屬性"},
			{Type: "strategy", Value: "用轉珠/改變掉落覆蓋；注意依賴被禁珠的隊伍收益下降"},
		},
	},
	{
		Slug: "board-refresh", Name: "刷新符石", Group: "C",
		Mechanic: "進場／每回合重新洗版或把符石轉化",
		Keywords: []string{"刷新符石", "洗版", "符石轉化"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "fixed-board", Note: "固定版面覆蓋"},
			{Type: "strategy", Value: "每回重置型需每回升啟固定版面或轉珠"},
		},
	},
	{
		Slug: "rune-attr-flip", Name: "屬性轉換／敵轉X", Group: "C",
		Mechanic: "敵人自身或符石屬性轉換（敵轉水/火/木/光/暗、光暗轉換）",
		Keywords: []string{"敵轉", "轉屬", "光暗轉換", "屬性轉換"},
		Links:    []string{"敵轉", "轉屬"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "ignore-shadow-shift", Note: "無視移形換影"},
			{Type: "card_tag", Value: "fixed-board", Note: "固定版面"},
			{Type: "strategy", Value: "依敵人屬性調整輸出屬性；敵轉屬會改變剋屬關係"},
		},
	},

	// ───────────────────── D. 玩家控制／削弱類 ─────────────────────
	{
		Slug: "skill-lock", Name: "技能封鎖", Group: "D",
		Mechanic: "封鎖我方主動技能（全體／屬性／側員）",
		Keywords: []string{"技能封鎖", "封鎖技能"},
		Links:    []string{"技能封鎖"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "unlock", Note: "解鎖"},
			{Type: "card_tag", Value: "lock-protect", Note: "防鎖"},
			{Type: "strategy", Value: "進場前先開關鍵技能；解鎖卡本身多數無視封鎖；避免依賴技能磨隊"},
		},
	},
	{
		Slug: "skill-reset", Name: "技能重置", Group: "D",
		Mechanic: "重置我方技能 CD（不可使用狀態）",
		Keywords: []string{"技能重置", "重置"},
		Links:    []string{"技能重置"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "cd-reduce", Note: "重新蓄能"},
			{Type: "card_tag", Value: "ep-recover", Note: "回 EP"},
			{Type: "strategy", Value: "重置後重新開技；帶短 CD/EP 卡；常駐型效果影響較小"},
		},
	},
	{
		Slug: "leader-skill-nullify", Name: "隊長技失效／封鎖", Group: "D",
		Mechanic: "極少數特殊關卡規則（如靈罩塔），召喚師不能發動隊長技能；沒有直接解除對策，但關卡整體通常偏簡單",
		Keywords: []string{"隊長技失效", "隊長技封鎖", "不能發動隊長技能"},
		Links:    []string{"隊長技封鎖"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "direct-damage", Note: "強力直傷砲直接炸過（仍須破除對應敵盾）"},
			{Type: "strategy", Value: "無直接解除對策（極少關卡出現，如靈罩塔）；利用關卡整體偏簡單的設計，改以高倍率直傷砲直接炸過並處理對應敵盾"},
		},
	},
	{
		Slug: "imprison", Name: "禁錮", Group: "D",
		Mechanic: "成員被禁錮無法行動",
		Keywords: []string{"禁錮", "鎖鏈"},
		Links:    []string{"禁錮"},
		Counters: []model.Counter{
			{Type: "strategy", Value: "靠其他成員輸出；減傷/意志撐過；防拘束為隊伍技"},
		},
	},
	{
		Slug: "buff-strip", Name: "附加消除", Group: "D",
		Mechanic: "消除我方所有附加效果（buff），並重置受影響成員 CD",
		Keywords: []string{"附加消除"},
		Links:    []string{"附加消除", "附加消除重置"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "ignore-buff-strip", Note: "無視附加消除"},
			{Type: "strategy", Value: "被消後重開常駐；避免依賴長 buff；附消重置會連 CD 重置"},
		},
	},
	{
		Slug: "heal-zero", Name: "回復歸零", Group: "D",
		Mechanic: "我方回復力變 0／零化／減弱",
		Keywords: []string{"回復變0", "回復力變0", "回復力零化", "回零化", "回復封印", "回復力減弱"},
		Links:    []string{"回復變0", "回復力變0"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "damage-reduction", Note: "減傷扛"},
			{Type: "card_tag", Value: "hard-reduction", Note: "硬減傷"},
			{Type: "strategy", Value: "回復為 0 期間吸血/溢補失效；高血隊硬扛、速殺、減傷"},
		},
	},
	{
		Slug: "heal-reversal", Name: "回復顛倒", Group: "D",
		Mechanic: "回復轉為傷害（補血變扣血）",
		Keywords: []string{"回復顛倒"},
		Links:    []string{"回復顛倒"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "ignore-heal-reversal", Note: "無視回復顛倒"},
			{Type: "strategy", Value: "不補血或改用護盾/減傷；控血"},
		},
	},
	{
		Slug: "time-shrink", Name: "轉珠時間縮短", Group: "D",
		Mechanic: "移動符石時間減少（可為多回合／百分比）",
		Keywords: []string{"秒轉珠", "轉珠減", "轉珠時間", "移動符石時間"},
		Links:    []string{"改變移動符石時間"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "move-time-extend", Note: "延長轉珠時間抵銷"},
			{Type: "card_tag", Value: "ignore-time-shrink-terrain", Note: "無視縮時地型"},
			{Type: "strategy", Value: "延時卡或簡化路線；「硬 2 秒」型可能無法延長（看卡面）"},
		},
	},
	{
		Slug: "atk-down", Name: "減攻／弱攻", Group: "D",
		Mechanic: "我方攻擊力下降（條件式或常駐）",
		Keywords: []string{"減攻", "弱攻", "攻擊減弱", "攻擊力減少"},
		Links:    []string{"攻擊減弱", "強化符石攻擊減弱", "水屬弱攻", "暗外弱攻"},
		Counters: []model.Counter{
			{Type: "strategy", Value: "避免觸發（不消指定珠）；提高 Combo；轉屬；帶高倍率隊長"},
		},
	},
	{
		Slug: "recovery-down", Name: "減回", Group: "D",
		Mechanic: "我方回復力下降（含無限回）",
		Keywords: []string{"減回", "回復遞減", "回復力下降", "回復力減少"},
		Counters: []model.Counter{
			{Type: "strategy", Value: "不依賴回復；防毒/減傷；速殺"},
		},
	},
	{
		Slug: "incoming-up", Name: "我方受傷增加", Group: "D",
		Mechanic: "我方受到的傷害增加",
		Keywords: []string{"受到傷害"},
		Links:    []string{"我方受傷增加"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "hard-reduction", Note: "硬減傷"},
			{Type: "card_tag", Value: "damage-reduction", Note: "減傷"},
			{Type: "card_tag", Value: "undying", Note: "意志"},
			{Type: "strategy", Value: "高血線、減傷、意志、迴避"},
		},
	},
	{
		Slug: "cd-increase", Name: "CD 干擾", Group: "D",
		Mechanic: "進場技能 CD 增加／技能回復型干擾（部分機制待驗證）",
		Keywords: []string{"CD+1", "CD + 1", "CD+2", "CD+3", "CD+4", "CD+5", "CD+6", "CD+7", "CD+8", "CD+9", "CD+10", "CD增加", "技能CD+", "技能回復", "EP-10", "EP-9", "EP-8", "EP-7", "EP-6", "EP-5", "EP-4", "EP-3", "EP-2", "EP-1"},
		Anti:     []string{"敵人行動CD", "敵方行動CD"},
		Links:    []string{"技能回復"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "cd-reduce", Note: "減 CD"},
			{Type: "card_tag", Value: "ep-recover", Note: "回 EP"},
			{Type: "strategy", Value: "進場先放短 CD 技能墊檔"},
		},
	},
	{
		Slug: "enemy-cd-change", Name: "敵方 CD 調整／首次攻擊 CD", Group: "D",
		Mechanic: "進場或特定條件將敵人攻擊頻率／首次攻擊變為固定 CD N（如 CD1、CD2）",
		Keywords: []string{"CD1", "CD2", "CD3", "CD4", "CD5", "CD6", "CD7", "CD8", "CD9", "敵人首次攻擊變為CD", "敵人首次攻擊延長至CD", "攻擊頻率變為CD", "首攻CD"},
		Anti:     []string{"CD+", "CD-", "CD回復"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "delay", Note: "延遲（敵人行動 CD + X）"},
			{Type: "card_tag", Value: "immobilize", Note: "控場／無法行動"},
			{Type: "strategy", Value: "用延遲（CD + X）或控場延長敵人行動間隔"},
		},
	},
	{
		Slug: "hp-cost-skill", Name: "開技代價", Group: "D",
		Mechanic: "發動技能需支付生命／代價",
		Keywords: []string{"開技消耗", "生命禁咒", "EP代價", "開技扣血"},
		Links:    []string{"開技代價", "生命禁咒"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "ignore-skill-hp-cost", Note: "無視開技扣血"},
			{Type: "card_tag", Value: "ignore-ability-point-cost", Note: "無視能力點消耗"},
			{Type: "card_tag", Value: "ignore-two-phase-cost", Note: "無視兩相消耗"},
			{Type: "card_tag", Value: "heal", Note: "回血"},
			{Type: "strategy", Value: "避免連續開技；開技前確認血線"},
		},
	},
	{
		Slug: "dragoncore-disrupt", Name: "龍脈干擾", Group: "D",
		Mechanic: "重置／擊碎龍脈儀或吸收龍脈能量減傷",
		Keywords: []string{"龍脈", "龍刻"},
		Links:    []string{"龍脈"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "dragoncore-restore", Note: "還原龍脈儀"},
			{Type: "card_tag", Value: "dragoncore-charge", Note: "龍脈儀蓄能"},
			{Type: "strategy", Value: "不依賴龍刻；武裝龍刻抗性；擊碎型需重新蓄能"},
		},
	},
	{
		Slug: "countdown", Name: "終結倒數", Group: "D",
		Mechanic: "N 回合倒數後全隊死亡（需解除或速殺）",
		Keywords: []string{"終結倒數", "倒數"},
		Links:    []string{"終結倒數"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "countdown-remove", Note: "解除終結倒數"},
			{Type: "card_tag", Value: "damage-up", Note: "速殺"},
			{Type: "card_tag", Value: "direct-damage", Note: "直傷速殺"},
			{Type: "strategy", Value: "倒數前擊殺或帶解除卡；每層獨立倒數"},
		},
	},
	{
		Slug: "death-cycle", Name: "殞命輪迴", Group: "D",
		Mechanic: "數回合後全隊殞命（輪迴型）",
		Keywords: []string{"殞命"},
		Links:    []string{"殞命輪迴"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "death-cycle-remove", Note: "解除殞命輪迴"},
			{Type: "card_tag", Value: "death-cycle-protect", Note: "防殞命輪迴"},
			{Type: "card_tag", Value: "damage-up", Note: "速殺"},
			{Type: "strategy", Value: "速殺；控回合"},
		},
	},
	{
		Slug: "stone-prison", Name: "石牢", Group: "D",
		Mechanic: "符石被石牢封住（無法消除）",
		Keywords: []string{"石牢"},
		Links:    []string{"石牢"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "ignore-stone-prison", Note: "無視石牢"},
			{Type: "card_tag", Value: "stone-prison-remove", Note: "解除石牢"},
			{Type: "card_tag", Value: "free-arrange", Note: "排珠繞開"},
			{Type: "strategy", Value: "排珠繞開石牢格；解除/無視卡"},
		},
	},
	{
		Slug: "start-buoy", Name: "起動浮標", Group: "D",
		Mechanic: "特殊起點標記（魔優先等），影響轉珠（待驗證）",
		Keywords: []string{"起動浮標"},
		Links:    []string{"起動浮標"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "buoy-remove", Note: "解除起動浮標"},
			{Type: "strategy", Value: "依浮標規則起手；機制待驗證"},
		},
	},
	{
		Slug: "status-ailment", Name: "狀態異常", Group: "D",
		Mechanic: "對我方成員施加異常：疲憊、休眠、風壓、麻痺、沉默、封脈、觸電、漆黑、束縛、威壓、囚錮",
		Keywords: []string{"疲憊", "休眠", "風壓", "麻痺", "痲痺", "沉默", "封脈", "漆黑", "束縛", "威壓", "囚錮", "幽閉"},
		Links:    []string{"狀態異常"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "excited-status", Note: "亢奮（解除/免疫疲憊等）"},
			{Type: "card_tag", Value: "fatigue-remove", Note: "解除疲憊"},
			{Type: "card_tag", Value: "sleep-remove", Note: "解除休眠"},
			{Type: "card_tag", Value: "wind-pressure-remove", Note: "解除風壓"},
			{Type: "card_tag", Value: "paralysis-remove", Note: "解除麻痺"},
			{Type: "card_tag", Value: "silence-remove", Note: "解除沉默"},
			{Type: "card_tag", Value: "pulse-seal-remove", Note: "解除封脈"},
			{Type: "card_tag", Value: "lock-protect", Note: "防鎖類覆蓋"},
			{Type: "strategy", Value: "狀態覆蓋（亢奮）或速殺；不同異常不同解"},
		},
	},
	{
		Slug: "hp-prison", Name: "生命囚錮", Group: "D",
		Mechanic: "我方生命力上限被壓低（如囚錮至 50%）",
		Keywords: []string{"生命力囚錮", "血量囚錮", "血量囚禁", "生命囚錮"},
		Links:    []string{"生命囚錮"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "hp-prison-remove", Note: "解除血量囚錮"},
			{Type: "card_tag", Value: "heal", Note: "高回復"},
			{Type: "strategy", Value: "解除囚錮；速殺；上限壓縮時補血受限"},
		},
	},
	{
		Slug: "decay-value", Name: "崩壞值／混沌值／鏽化值", Group: "D",
		Mechanic: "場地級累積值，滿值受罰（場景技能）",
		Keywords: []string{"崩壞值", "混沌值", "鏽化值"},
		Links:    []string{"崩壞值", "混沌值", "鏽化值"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "decay-resistance", Note: "崩壞值抗性"},
			{Type: "card_tag", Value: "rust-resistance", Note: "鏽化值抗性"},
			{Type: "card_tag", Value: "chaos-resistance", Note: "混沌值抗性"},
			{Type: "strategy", Value: "速殺；控制回合數"},
		},
	},
	{
		Slug: "hp-to-one", Name: "命懸一線", Group: "D",
		Mechanic: "首回合把我方生命減至 1",
		Keywords: []string{"命懸一線"},
		Links:    []string{"命懸一線"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "heal", Note: "立即回血"},
			{Type: "card_tag", Value: "dodge", Note: "迴避"},
			{Type: "strategy", Value: "進場先保命再回血；避免在血 1 時吃攻擊"},
		},
	},

	{
		Slug: "step-limit", Name: "步數限制", Group: "D",
		Mechanic: "每回合限定在 N 步（或區間 M–N 步）內完成轉珠",
		Keywords: []string{"步限制", "步數盾"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "ignore-step-limit", Note: "無視步數限制"},
			{Type: "card_tag", Value: "free-arrange", Note: "排珠"},
			{Type: "strategy", Value: "先規劃最短路線或精算區間步數再起手；固定版面／排珠類技能可繞過步數壓力"},
		},
	},
	{
		Slug: "status-slot-occupy", Name: "狀態欄佔位（精靈守護／寶石等，上限4格）", Group: "D",
		Mechanic: "不算單純增益或負面，對召喚師左上方狀態欄施加佔位狀態（上限 4 格），常搭配「沒有該守護狀態就無法造成傷害」",
		Keywords: []string{"精靈守護狀態", "寶石狀態"},
		Counters: []model.Counter{
			{Type: "strategy", Value: "左上方狀態欄上限 4 個，避免開「消除附加效果」或擠掉守護狀態導致無法對敵人造成傷害"},
		},
	},
	{
		Slug: "heart-throbbing-threshold", Name: "心動臨界", Group: "D",
		Mechanic: "悸動指數需 ≥ 門檻才能發動龍刻脈動、主動技能及龍刻技能；開技扣指數、首批消除指定心符石回升",
		Keywords: []string{"心動臨界", "悸動指數"},
		Counters: []model.Counter{
			{Type: "strategy", Value: "控制開技次數；每回合首批消除 1 組 ≥5 粒心符石維持悸動指數 ≥50"},
		},
	},

	// ───────────────────── E. 特殊機制／行為類 ─────────────────────
	{
		Slug: "scaling-attack", Name: "越戰越強（動態倍率）", Group: "E",
		Mechanic: "攻擊力隨血量降低／攻擊次數／Combo 等條件遞增",
		Keywords: []string{"越戰越強", "越攻越強", "越扣越強", "溢怒加攻", "血多越強", "越低越強", "Combo越低越強", "屬多越強", "屬少越強", "種多越強", "數多越強"},
		Links:    []string{"越攻越強", "越戰越強"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "hard-reduction", Note: "硬減傷"},
			{Type: "card_tag", Value: "dodge", Note: "迴避"},
			{Type: "card_tag", Value: "undying", Note: "意志"},
			{Type: "card_tag", Value: "damage-up", Note: "一次爆發"},
			{Type: "strategy", Value: "越戰越強→壓血後一次爆發；越攻越強→速殺/迴避；拖久必崩"},
		},
	},
	{
		Slug: "combo-attack", Name: "連擊", Group: "E",
		Mechanic: "敵人一次攻擊多段（連擊 N 下）",
		Keywords: []string{"連擊", "狂擊"},
		Anti:     []string{"盾", "法印", "首消", "Combo】"},
		Links:    []string{"連擊"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "hard-reduction", Note: "硬減傷"},
			{Type: "card_tag", Value: "undying", Note: "意志"},
			{Type: "card_tag", Value: "dodge", Note: "迴避"},
			{Type: "card_tag", Value: "lifesteal", Note: "吸血"},
			{Type: "strategy", Value: "高血線/減傷 Loop；爆發速殺"},
		},
	},
	{
		Slug: "low-hp-chase", Name: "低血追擊", Group: "E",
		Mechanic: "敵人血量低於門檻後追加攻擊／狂暴",
		Keywords: []string{"低血追擊", "血弱", "狂暴", "低血"},
		Links:    []string{"低血追擊"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "undying", Note: "意志"},
			{Type: "card_tag", Value: "damage-up", Note: "一次帶走"},
			{Type: "strategy", Value: "控制敵血避免進低血區，再一次帶走"},
		},
	},
	{
		Slug: "chase-zero", Name: "追擊零化", Group: "E",
		Mechanic: "未達成條件時我方該回合傷害歸 0 且敵人追擊",
		Keywords: []string{"零化"},
		Links:    []string{"追擊零化"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "ignore-chase-zero", Note: "無視追擊零化"},
			{Type: "card_tag", Value: "fixed-board", Note: "固定版面達成條件"},
			{Type: "card_tag", Value: "free-arrange", Note: "排珠達成條件"},
			{Type: "strategy", Value: "達成首消條件（排珠/固版）避免零化"},
		},
	},
	{
		Slug: "unresolved-absorb", Name: "未消傷害吸收", Group: "E",
		Mechanic: "未消除指定符石時，敵方吸收傷害並回復／反擊",
		Keywords: []string{"傷害吸收"},
		Links:    []string{"未消傷害吸收", "非強化傷害吸收", "種族傷害吸收"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "fixed-board", Note: "固定版面確保消除"},
			{Type: "card_tag", Value: "free-arrange", Note: "排珠確保消除"},
			{Type: "strategy", Value: "消除被吸收屬性或非強化珠；改輸出屬性避免餵血"},
		},
	},
	{
		Slug: "first-clear-conditional", Name: "首消屬性條件", Group: "E",
		Mechanic: "首批消除條件不符 → 傷害無效／化血／反擊",
		Keywords: []string{"首消水傷害", "首消火傷害", "首消木傷害", "首消光傷害", "首消暗傷害", "首消心傷害", "傷害化血", "傷害零化"},
		Links:    []string{"首消傷害無效"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "fixed-board", Note: "固定版面達成首消條件"},
			{Type: "card_tag", Value: "free-arrange", Note: "排珠達成"},
			{Type: "card_tag", Value: "direct-damage", Note: "直傷繞過（部分）"},
			{Type: "strategy", Value: "達成首消條件；條件不符傷害無效/化血"},
		},
	},
	{
		Slug: "reverse-first-clear", Name: "反首消盾", Group: "E",
		Mechanic: "首批消除禁止指定屬性（消除即反擊／化血）",
		Keywords: []string{"反首消", "反全消"},
		Links:    []string{"反首消盾"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "ignore-reverse-first-clear-shield", Note: "無視反首消盾"},
			{Type: "card_tag", Value: "free-arrange", Note: "排珠避開該屬性"},
			{Type: "strategy", Value: "避免首消指定屬性；用兼屬/他屬輸出"},
		},
	},
	{
		Slug: "surprise-attack", Name: "突擊／先攻", Group: "E",
		Mechanic: "進場立即攻擊一次（無視我方行動）",
		Keywords: []string{"突擊", "先攻"},
		Links:    []string{"突擊", "先攻"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "undying", Note: "意志"},
			{Type: "card_tag", Value: "hard-reduction", Note: "硬減傷"},
			{Type: "card_tag", Value: "dodge", Note: "迴避"},
			{Type: "card_tag", Value: "damage-reduction", Note: "進場先開減傷"},
			{Type: "strategy", Value: "高血線進場；先制盾/意志；減少進場前的損血"},
		},
	},
	{
		Slug: "self-destruct", Name: "自爆／完爆", Group: "E",
		Mechanic: "敵人死亡或攻擊時自爆造成大量傷害（無視減傷/意志），並附帶電擊",
		Keywords: []string{"自爆", "完爆", "亡命爆擊"},
		Links:    []string{"自爆", "完爆"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "selfdestruct-remove", Note: "解除自爆"},
			{Type: "card_tag", Value: "direct-damage", Note: "直傷擊殺"},
			{Type: "strategy", Value: "控制擊殺時機（避開血線）；防爆隊伍技；直傷擊殺"},
		},
	},
	{
		Slug: "revive", Name: "復活", Group: "E",
		Mechanic: "死亡後復活並變強（N 次）",
		Keywords: []string{"復活"},
		Links:    []string{"復活"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "damage-up", Note: "預留爆發"},
			{Type: "card_tag", Value: "direct-damage", Note: "直傷收尾"},
			{Type: "strategy", Value: "預留技能二次帶走；控制復活次數"},
		},
	},
	{
		Slug: "ability-inherit", Name: "能力繼承", Group: "E",
		Mechanic: "死亡時把能力繼承給同伴",
		Keywords: []string{"能力繼承"},
		Links:    []string{"能力繼承"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "direct-damage", Note: "群體直傷"},
			{Type: "strategy", Value: "一次群體清場避免繼承；單體先殺繼承者"},
		},
	},
	{
		Slug: "companion-death", Name: "相殘／同歸", Group: "E",
		Mechanic: "同伴死亡時互相強化或同歸於盡",
		Keywords: []string{"相殘", "同歸", "隨伴同亡"},
		Links:    []string{"相殘", "同歸"},
		Counters: []model.Counter{
			{Type: "strategy", Value: "同時群殺或依序；避免先殺同伴觸發"},
		},
	},
	{
		Slug: "self-harm", Name: "自殘／自殺", Group: "E",
		Mechanic: "敵人自損生命（常作為組合技代價；對我方有利）",
		Keywords: []string{"自殘", "自殺"},
		Links:    []string{"自殘", "自殺"},
		Counters: []model.Counter{
			{Type: "strategy", Value: "對我方有利，正常輸出；常搭配其他敵技"},
		},
	},
	{
		Slug: "enemy-self-buff", Name: "天惠／士氣高昂", Group: "E",
		Mechanic: "敵人自我強化（攻擊力倍化、增血攻）",
		Keywords: []string{"天惠", "士氣高昂", "增血攻", "殺伴狂暴"},
		Links:    []string{"天惠", "士氣高昂"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "damage-up", Note: "速殺"},
			{Type: "strategy", Value: "速殺；高倍率爆發；天惠型會疊加"},
		},
	},
	{
		Slug: "summon-minion", Name: "召喚小怪", Group: "E",
		Mechanic: "戰鬥中召喚小怪",
		Keywords: []string{"召喚小怪", "召喚出", "召喚同伴"},
		Links:    []string{"召喚小怪"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "direct-damage", Note: "群體直傷"},
			{Type: "strategy", Value: "群攻清小怪；固定版面"},
		},
	},
	{
		Slug: "multi-phase", Name: "二段生命", Group: "E",
		Mechanic: "敵人有多段生命／變身階段",
		Keywords: []string{"二段生命", "多段生命"},
		Links:    []string{"二段生命"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "damage-up", Note: "留技能給第二階段"},
			{Type: "strategy", Value: "控制 CD，留爆發給第二階段"},
		},
	},
	{
		Slug: "enemy-escape", Name: "逃跑", Group: "E",
		Mechanic: "敵人會逃跑（需在時限內擊殺）",
		Keywords: []string{"逃跑"},
		Links:    []string{"敵人逃跑效果"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "direct-damage", Note: "直傷"},
			{Type: "strategy", Value: "速殺"},
		},
	},
	{
		Slug: "quiz", Name: "請回答問題", Group: "E",
		Mechanic: "場景互動問答（答錯受罰）",
		Keywords: []string{"請回答問題"},
		Links:    []string{"請回答問題"},
		Counters: []model.Counter{
			{Type: "strategy", Value: "正確作答"},
		},
	},
	{
		Slug: "barrage", Name: "彈幕", Group: "E",
		Mechanic: "彈幕型場景攻擊",
		Keywords: []string{"彈幕"},
		Links:    []string{"彈幕"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "ignore-shot", Note: "無視射擊"},
			{Type: "card_tag", Value: "shot-remove", Note: "解除射擊"},
			{Type: "strategy", Value: "排珠避彈幕"},
		},
	},
	{
		Slug: "trigger-passive", Name: "觸發型被動", Group: "E",
		Mechanic: "以「進場／首回／每回／攻後／受攻／開技／消除／回合結束」+「⏵⇒」描述的條件型敵技（解析特徵）",
		Counters: []model.Counter{
			{Type: "strategy", Value: "解析 trigger→effect 後按效果應對"},
		},
	},
	{
		Slug: "mark", Name: "印記／氣", Group: "E",
		Mechanic: "版面或敵人身上的印記／氣場，需累積或清除",
		Keywords: []string{"印記", "陽之氣", "炎之氣", "雷之氣", "佑律"},
		Links:    []string{"力的印記"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "ignore-force-mark", Note: "無視力的印記"},
			{Type: "card_tag", Value: "ignore-yang-qi", Note: "無視陽之氣"},
			{Type: "card_tag", Value: "ignore-flame-qi", Note: "無視炎之氣"},
			{Type: "card_tag", Value: "ignore-thunder-qi", Note: "無視雷之氣"},
			{Type: "card_tag", Value: "ignore-blessing-law", Note: "無視佑律"},
			{Type: "strategy", Value: "依印記種類清除/疊加；速殺"},
		},
	},
	{
		Slug: "terrain", Name: "地型", Group: "E",
		Mechanic: "版面地型效果（持續或觸發）",
		Keywords: []string{"地型", "荊棘符石"},
		Links:    []string{"灼熱地型", "火焰地型", "血浴地型", "縮時地型", "角色符石地型", "防禦地型", "結界地型"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "ignore-scorching-terrain", Note: "無視灼熱地型"},
			{Type: "card_tag", Value: "ignore-flame-terrain", Note: "無視火焰地型"},
			{Type: "card_tag", Value: "ignore-bloodbath-terrain", Note: "無視血浴地型"},
			{Type: "card_tag", Value: "ignore-time-shrink-terrain", Note: "無視縮時地型"},
			{Type: "card_tag", Value: "ignore-character-rune-terrain", Note: "無視角色符石地型"},
			{Type: "card_tag", Value: "ignore-defense-terrain", Note: "無視防禦地型"},
			{Type: "card_tag", Value: "barrier-remove", Note: "解除結界地型"},
			{Type: "strategy", Value: "排珠避開；固定版面；地型常與場景技能並存"},
		},
	},
	{
		Slug: "hazard", Name: "場地災害", Group: "E",
		Mechanic: "黑洞、暴風、射擊、一步一傷等移動干擾",
		Keywords: []string{"黑洞", "暴風", "射擊", "一步一傷", "連環光牢"},
		Links:    []string{"黑洞", "暴風", "射擊", "一步一傷"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "ignore-blackhole", Note: "無視黑洞"},
			{Type: "card_tag", Value: "ignore-storm", Note: "無視暴風"},
			{Type: "card_tag", Value: "ignore-shot", Note: "無視射擊"},
			{Type: "card_tag", Value: "ignore-per-step-damage", Note: "無視一步一傷"},
			{Type: "card_tag", Value: "storm-remove", Note: "解除暴風"},
			{Type: "card_tag", Value: "shot-remove", Note: "解除射擊"},
			{Type: "strategy", Value: "排珠避開；延時"},
		},
	},
	{
		Slug: "scene-skill", Name: "場景技能", Group: "E",
		Mechanic: "關卡層級技能（獨立 id 10xxx），與敵人技能並存",
		Keywords: []string{"場景技能"},
		Links:    []string{"場景技能"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "ignore-step-limit", Note: "無視步數限制"},
			{Type: "card_tag", Value: "ignore-traffic-light", Note: "無視紅綠燈"},
			{Type: "strategy", Value: "依場景技能逐條應對；速殺"},
		},
	},
	{
		Slug: "enemy-counter", Name: "反擊／反彈", Group: "E",
		Mechanic: "敵人受擊或攻擊時反打我方（含反彈傷害）",
		Keywords: []string{"反擊", "反彈"},
		Links:    []string{"反擊", "反彈"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "hard-reduction", Note: "硬減傷"},
			{Type: "card_tag", Value: "dodge", Note: "迴避"},
			{Type: "card_tag", Value: "undying", Note: "意志"},
			{Type: "card_tag", Value: "damage-reduction", Note: "減傷"},
			{Type: "strategy", Value: "減傷/意志扛反擊；控制攻擊次數與時機"},
		},
	},

	{
		Slug: "two-phase-consume", Name: "兩相消耗／機制消耗", Group: "E",
		Mechanic: "敵方消耗自身生命或發動攻擊時，按比例消耗召喚師生命力；屬機制殺，非反饋傷害",
		Keywords: []string{"兩相消耗", "敵攻⏵消耗", "敵攻消耗", "消耗召喚師"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "ignore-two-phase-cost", Note: "無視兩相消耗"},
			{Type: "card_tag", Value: "enemy-skill-dmg-zero", Note: "敵技減傷至 0"},
			{Type: "strategy", Value: "屬機制殺而非反饋傷害；傳統減傷（含意志）無效，需帶『無視兩相消耗』或『敵技減傷至 0』技能"},
		},
	},
	{
		Slug: "feedback-damage", Name: "反饋傷害", Group: "E",
		Mechanic: "違反條件或敵人受擊／死亡時，按攻擊力百分比反打我方（反饋／垂死反饋／連續反饋）",
		Keywords: []string{"反饋", "垂死反饋"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "feedback-protect", Note: "防反饋"},
			{Type: "card_tag", Value: "hard-reduction", Note: "硬減傷"},
			{Type: "card_tag", Value: "dodge", Note: "迴避"},
			{Type: "card_tag", Value: "undying", Note: "意志"},
			{Type: "card_tag", Value: "damage-reduction", Note: "減傷"},
			{Type: "strategy", Value: "吻合條件避免觸發；防反饋最穩，否則以硬減傷／意志／迴避扛反打；注意反饋%數與次數"},
		},
	},
	{
		Slug: "life-drain-lp", Name: "生命枯竭【LP／靈魂值】", Group: "E",
		Mechanic: "敵人攻擊時扣除召喚師的 LP／靈魂值，歸 0 即死亡",
		Keywords: []string{"生命枯竭", "靈魂值【"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "delay", Note: "延遲敵人（減少攻擊次數）"},
			{Type: "card_tag", Value: "immobilize", Note: "使敵人無法行動"},
			{Type: "card_tag", Value: "dodge", Note: "迴避攻擊"},
			{Type: "strategy", Value: "速殺或延遲／無法行動敵人以減少扣 LP 次數；靈魂值型注意進場配置的初始點數"},
		},
	},
	{
		Slug: "destruction-wheel", Name: "破壞輪", Group: "E",
		Mechanic: "隊長出現破壞輪圖示，敵人死亡後引爆，按 % 扣除召喚師生命力",
		Keywords: []string{"破壞輪"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "enemy-skill-dmg-zero", Note: "敵技減傷至 0"},
			{Type: "card_tag", Value: "hard-reduction", Note: "硬減傷"},
			{Type: "card_tag", Value: "dodge", Note: "迴避"},
			{Type: "card_tag", Value: "undying", Note: "意志"},
			{Type: "card_tag", Value: "heal", Note: "回血"},
			{Type: "strategy", Value: "控制擊殺順序與時機，先在血線安全時引爆；百分比扣除需硬減傷／敵技減傷至 0 或高回復撐過"},
		},
	},
	{
		Slug: "shape-curse", Name: "形之詛咒", Group: "E",
		Mechanic: "以指定形狀首批消除 ≥5 粒符石時，按 % 扣除召喚師生命力",
		Keywords: []string{"形之詛咒"},
		Counters: []model.Counter{
			{Type: "strategy", Value: "避免以【十】／【一】／【｜】等指定形狀首批消除 ≥5 粒；改以其他形狀消珠"},
		},
	},
	{
		Slug: "space-quake", Name: "空間震", Group: "E",
		Mechanic: "隊中缺少指定成員時，進場按 % 扣除召喚師生命力",
		Keywords: []string{"空間震"},
		Counters: []model.Counter{
			{Type: "strategy", Value: "帶上卡面指定的成員（如「五河士道」）避免進場扣血；否則進場前確認血線"},
		},
	},

	// ───────────── 2026-12 現代敵技補齊（依 data/tos.db 實抓名稱核對） ─────────────
	{
		Slug: "start-end-shield", Name: "始終盾／起結有序", Group: "A",
		Mechanic: "轉珠必須從指定位置起手、並在指定位置結束，否則傷害無效",
		Keywords: []string{"始終盾", "起結有序", "紅綠燈", "起手盾"},
		Links:    []string{"始終盾", "起結有序"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "ignore-start-end", Note: "無視起結有序"},
			{Type: "card_tag", Value: "free-arrange", Note: "排珠控制起點與終點"},
			{Type: "strategy", Value: "依「起→結」標記規劃路線；排珠卡可精準控制首尾位置"},
		},
	},
	{
		Slug: "first-clear-full-board-shield", Name: "全版消除盾", Group: "A",
		Mechanic: "首批消除必須覆蓋整版（消盡全版符石）才造成傷害",
		Keywords: []string{"全版消除盾", "首消全版盾", "全版消除"},
		Links:    []string{"全版消除盾"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "ignore-first-clear-full-board-shield", Note: "無視首消全版盾"},
			{Type: "card_tag", Value: "fixed-board", Note: "固定版面一次全消"},
			{Type: "card_tag", Value: "free-arrange", Note: "排珠覆蓋全版"},
			{Type: "strategy", Value: "排珠讓首批消除覆蓋全版；固定版面最穩"},
		},
	},
	{
		Slug: "first-clear-group-attr-shield", Name: "首消組數屬性盾", Group: "A",
		Mechanic: "首批消除指定屬性符石需達 N 組（首消≥N組屬性符石盾）",
		Keywords: []string{"首消組數屬性符石盾", "組數屬性符石盾", "組屬性符石盾", "組屬性符石", "組屬盾", "組數"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "ignore-first-clear-group-attr-shield", Note: "無視首消組數屬性盾"},
			{Type: "card_tag", Value: "free-arrange", Note: "排珠湊組數"},
			{Type: "card_tag", Value: "fixed-board", Note: "固定版面預排組數"},
			{Type: "strategy", Value: "先數指定屬性顆數再排成 ≥N 組；避免多餘消除打亂組數"},
		},
	},
	{
		Slug: "first-clear-same-type-shield", Name: "首消相同種類盾", Group: "A",
		Mechanic: "首批消除的每組符石必須是相同種類（同屬性）",
		Keywords: []string{"首消相同種類盾", "相同種類"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "ignore-first-clear-same-type-shield", Note: "無視首消相同種類盾"},
			{Type: "card_tag", Value: "free-arrange", Note: "排珠控制每組種類"},
			{Type: "strategy", Value: "排珠確保每組首消符石同種類；避開混合消"},
		},
	},
	{
		Slug: "first-clear-different-type-shield", Name: "首消不同種類盾", Group: "A",
		Mechanic: "首批消除的每組符石必須是不同種類（不同屬性）",
		Keywords: []string{"首消不同種類盾", "不同種類"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "ignore-first-clear-different-type-shield", Note: "無視首消不同種類盾"},
			{Type: "card_tag", Value: "free-arrange", Note: "排珠控制每組種類"},
			{Type: "strategy", Value: "排珠讓首消各組屬性互不相同"},
		},
	},
	{
		Slug: "percent-shield", Name: "百分比防禦盾", Group: "A",
		Mechanic: "敵人對所有傷害減免固定百分比（20%盾、晶硬化95%）",
		Keywords: []string{"%盾", "％盾", "晶硬化", "%防禦盾", "％防禦盾", "【防禦盾"},
		Links:    []string{"%防禦盾"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "ignore-percent-shield", Note: "無視%數盾"},
			{Type: "card_tag", Value: "damage-up", Note: "高倍率硬破"},
			{Type: "card_tag", Value: "direct-damage", Note: "直傷繞過"},
			{Type: "strategy", Value: "用無視%數盾或直傷；否則只能以倍率硬打"},
		},
	},
	{
		Slug: "stealth", Name: "隱身", Group: "A",
		Mechanic: "敵人隱身，需解除或特定條件才會現身",
		Keywords: []string{"隱身"},
		Links:    []string{"隱身"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "stealth-remove", Note: "解除隱身"},
			{Type: "card_tag", Value: "direct-damage", Note: "直傷"},
			{Type: "strategy", Value: "帶解除隱身卡或先撐過隱身回合"},
		},
	},
	{
		Slug: "damage-reduction-resistance", Name: "減傷抗性", Group: "A",
		Mechanic: "敵人帶減傷，需「無視減傷抗性／指定減傷抗性敵技」才穿透",
		Keywords: []string{"首消多種減傷盾", "替罪山羊", "減傷抗性"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "ignore-damage-reduction-resistance", Note: "無視減傷抗性"},
			{Type: "card_tag", Value: "ignore-enemy-damage-reduction", Note: "無視敵身減傷"},
			{Type: "card_tag", Value: "direct-damage", Note: "直傷"},
			{Type: "strategy", Value: "以無視減傷抗性卡或直傷穿透；一般增傷無效"},
		},
	},
	{
		Slug: "convert-skill-nullify", Name: "轉珠技無效", Group: "A",
		Mechanic: "敵技令轉珠（符石轉化）類技能無效",
		Keywords: []string{"轉珠技無效"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "direct-damage", Note: "直傷不依賴轉珠"},
			{Type: "card_tag", Value: "free-arrange", Note: "排珠手動處理版面"},
			{Type: "strategy", Value: "改用不靠轉珠技的輸出（直傷/排珠）"},
		},
	},
	{
		Slug: "seal-stone-array", Name: "封界石陣", Group: "B",
		Mechanic: "封界石陣佔據指定格數，限制可消除範圍",
		Keywords: []string{"封界石陣", "惡夢的鐵檻"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "free-arrange", Note: "排珠避開被封格"},
			{Type: "strategy", Value: "在剩餘格內排珠；被封格數愈多愈需精算路線"},
		},
	},
	{
		Slug: "soul-stun", Name: "魂暈／拘魂", Group: "D",
		Mechanic: "對我方成員附加魂暈／魂離／怨念／拘魂等靈魂狀態",
		Keywords: []string{"魂暈", "魂離", "怨念", "拘魂"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "excited-status", Note: "亢奮狀態覆蓋"},
			{Type: "card_tag", Value: "heal", Note: "回血維持"},
			{Type: "strategy", Value: "速殺縮短狀態回合；以亢奮/解狀態卡覆蓋"},
		},
	},
	{
		Slug: "mana-pulse", Name: "脈流", Group: "D",
		Mechanic: "脈流鎖定發動技能成員的屬性（機制待驗證）",
		Keywords: []string{"脈流"},
		Counters: []model.Counter{
			{Type: "strategy", Value: "依脈流屬性調整輸出成員；機制細節待驗證"},
		},
	},
	{
		Slug: "spirit-shield", Name: "靈罩", Group: "A",
		Mechanic: "靈罩需以指定形狀（正方 3x3）消除 N 重才能破除",
		Keywords: []string{"靈罩"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "free-arrange", Note: "排珠湊正方 3x3"},
			{Type: "card_tag", Value: "fixed-board", Note: "固定版面預排形狀"},
			{Type: "strategy", Value: "依【正方 3x3】排珠；每重靈罩需各破一次"},
		},
	},
	{
		Slug: "ability-point-cost", Name: "能力點／戰力點代價", Group: "D",
		Mechanic: "開技需消耗能力點／戰力點，點數耗盡則禁開技",
		Keywords: []string{"能力點代價", "戰力點", "點能力點", "能力點上限"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "ignore-ability-point-cost", Note: "無視能力點消耗"},
			{Type: "strategy", Value: "節省開技次數，或帶無視能力點消耗卡"},
		},
	},
	{
		Slug: "skill-count-limit", Name: "技能霜禁", Group: "D",
		Mechanic: "限制每回合／每層可發動技能次數",
		Keywords: []string{"技能霜禁"},
		Counters: []model.Counter{
			{Type: "strategy", Value: "精簡開技，重要技能留給關鍵回合"},
		},
	},
	{
		Slug: "accumulated-rune-barrier", Name: "符石護盾（含食物盾）", Group: "A",
		Mechanic: "需累積消除指定屬性符石或指定食材圖示達 N 粒才能破盾",
		Keywords: []string{"符石護盾", "食物盾"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "ignore-accumulated-rune-shield", Note: "無視累積符石盾"},
			{Type: "card_tag", Value: "free-arrange", Note: "排珠累積消除數"},
			{Type: "strategy", Value: "累積消除指定屬性至門檻；注意跨回合是否重置"},
		},
	},
	{
		Slug: "blessing-rune-shield", Name: "加護符石盾", Group: "A",
		Mechanic: "場上必須有加護符石才能對敵人造成傷害；加護符石不能引爆，敵人每回合轉化／添加加護符石",
		Keywords: []string{"加護"},
		Anti:     []string{"增加護盾", "大魔女的加護"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "blessing-rune-create", Note: "添加或掉落加護符石"},
			{Type: "card_tag", Value: "ignore-multiplier-and-enemy-skill", Note: "此傷害無視加乘及敵人技能"},
			{Type: "strategy", Value: "以主動技／隊伍技添加或掉落加護符石覆蓋版面；手轉避開引爆並保留場上加護符石，否則對敵人傷害變 1"},
		},
	},
	{
		Slug: "holy-fruit-shield", Name: "毒蝕／不朽聖果", Group: "A",
		Mechanic: "場上需有 ≥N 個「毒蝕聖果」或「不朽聖果」才能對敵人造成傷害；聖果由場景條件凝實",
		Keywords: []string{"毒蝕聖果", "不朽聖果", "毒果凝實", "聖果凝實"},
		Counters: []model.Counter{
			{Type: "card_tag", Value: "ignore-holy-fruit", Note: "無視不朽／毒蝕聖果敵技"},
			{Type: "card_tag", Value: "free-arrange", Note: "排珠達成場景條件"},
			{Type: "strategy", Value: "依場景技條件（如【正方 3x3】首批消除 ≥9 粒指定屬性）累積聖果；或帶『全隊無視不朽／毒蝕聖果敵技』的隊伍（伊登／尼德霍格）直接無視"},
		},
	},
	{
		Slug: "temperature-critical", Name: "温律臨界", Group: "A",
		Mechanic: "温度需維持在指定區間（如 35–65°C）才可造成傷害；首批消除水符石降温、火符石升温",
		Keywords: []string{"温律臨界"},
		Counters: []model.Counter{
			{Type: "strategy", Value: "依卡面區間控制水／火符石首批消除粒數，讓温度留在有效範圍；偏離區間時全隊攻擊力變 0"},
		},
	},
}

// familyBySlug 是 EnemyFamilies 的索引。
var familyBySlug = func() map[string]*EnemyFamily {
	m := make(map[string]*EnemyFamily, len(EnemyFamilies))
	for i := range EnemyFamilies {
		m[EnemyFamilies[i].Slug] = &EnemyFamilies[i]
	}
	return m
}()

// FamilyBySlug 依 slug 取家族定義。
func FamilyBySlug(slug string) (*EnemyFamily, bool) {
	f, ok := familyBySlug[slug]
	return f, ok
}

// LinkFamilySlug 回傳維基 link= 家族頁對應的策展 slug；未收錄回傳空字串。
func LinkFamilySlug(link string) string {
	norm := matchNorm(link)
	if norm == "" {
		return ""
	}
	for i := range EnemyFamilies {
		if EnemyFamilies[i].matchLink(norm) {
			return EnemyFamilies[i].Slug
		}
	}
	return ""
}

// DetectFamilies 以 name（權威）→ link 家族頁 → effect/detail（退路）判定敵技家族。
// 回傳去重後的家族 slug（最多 maxDetectedFamilies 個）。
func DetectFamilies(name, link, effect string) []string {
	normName := matchNorm(name)
	normLink := matchNorm(link)
	// 轉引型 link（敵人技能/NNN、場景技能/NNN）不帶家族語意
	if strings.HasPrefix(normLink, "敵人技能/") {
		normLink = ""
	}
	var out []string
	add := func(slug string) {
		if len(out) >= maxDetectedFamilies {
			return
		}
		for _, x := range out {
			if x == slug {
				return
			}
		}
		out = append(out, slug)
	}
	for i := range EnemyFamilies {
		f := &EnemyFamilies[i]
		if f.matchKeywords(normName) {
			add(f.Slug)
		}
	}
	if normLink != "" {
		for i := range EnemyFamilies {
			f := &EnemyFamilies[i]
			// link 是家族頁，但卡面名稱若帶 Anti 特徵（如「首消水符石盾」掛在
			// 屬性符石盾家族頁下）仍應以名稱語意為準，避免連結頁把誤判帶回來。
			if f.matchLink(normLink) && !f.matchAnti(normName) {
				add(f.Slug)
			}
		}
	}
	if len(out) == 0 && effect != "" {
		normEffect := matchNorm(effect)
		for i := range EnemyFamilies {
			f := &EnemyFamilies[i]
			if f.matchKeywords(normEffect) {
				add(f.Slug)
			}
		}
	}
	return out
}

func (f *EnemyFamily) matchAnti(norm string) bool {
	for _, anti := range f.Anti {
		if strings.Contains(norm, matchNorm(anti)) {
			return true
		}
	}
	return false
}

func (f *EnemyFamily) matchKeywords(norm string) bool {
	if norm == "" || len(f.Keywords) == 0 {
		return false
	}
	if f.matchAnti(norm) {
		return false
	}
	for _, kw := range f.Keywords {
		if strings.Contains(norm, matchNorm(kw)) {
			return true
		}
	}
	return false
}

func (f *EnemyFamily) matchLink(normLink string) bool {
	for _, l := range f.Links {
		if matchNorm(l) == normLink {
			return true
		}
	}
	return false
}

// ───────────────────────── 卡片標籤定義 ─────────────────────────

func cardTag(slug, name, desc string) model.Tag {
	return model.Tag{Slug: slug, Name: name, Kind: "card", Description: desc, Src: "builtin"}
}

// CardTagDefs 是規則引擎會產出的卡片標籤定義（中文顯示名）。
// slug 對齊 tos-tools filterConstants 的官方卡面功能詞彙。
var CardTagDefs = []model.Tag{
	// 版面
	cardTag("fixed-board", "固定版面", "將版面固定為指定數量與位置"),
	cardTag("restore-board", "還原版面", "把版面還原到指定狀態"),
	cardTag("record-board", "記錄版面", "記錄並回放符石分佈"),
	cardTag("free-arrange", "排珠", "任意移動符石而不發動消除"),
	cardTag("move-time-extend", "延長轉珠時間", "增加移動符石時間"),
	cardTag("move-time-reduce", "減少轉珠時間", "減少移動符石時間（負面）"),
	cardTag("rune-convert", "符石轉化", "把符石轉化為指定屬性"),
	cardTag("race-rune-convert", "種族符石轉換", "將符石轉化、添加或產生為指定種族符石"),
	cardTag("rune-enhance", "符石強化", "製造強化符石"),
	cardTag("blessing-rune-create", "加護符石製造", "添加或掉落加護符石"),
	cardTag("explode", "引爆", "引爆符石"),
	cardTag("rune-remove", "移除符石", "移除符石"),
	cardTag("mass-board-convert", "大幅轉版", "大範圍轉化版面"),
	cardTag("board-five-attr", "五屬版面", "版面固定為五屬分佈"),
	cardTag("board-five-attr-heart", "五屬心版面", "版面固定為五屬及心"),
	cardTag("attr-share-water", "水符石兼具", "水符石兼具其他屬性效果"),
	cardTag("attr-share-fire", "火符石兼具", "火符石兼具其他屬性效果"),
	cardTag("attr-share-earth", "木符石兼具", "木符石兼具其他屬性效果"),
	cardTag("attr-share-light", "光符石兼具", "光符石兼具其他屬性效果"),
	cardTag("attr-share-dark", "暗符石兼具", "暗符石兼具其他屬性效果"),
	cardTag("attr-share-heart", "心符石兼具", "心符石兼具其他屬性效果"),
	cardTag("dissolve-two", "二消", "2 粒相連即可消除"),
	cardTag("dissolve-three", "三消", "3 粒相連即可消除"),
	cardTag("dissolve-four", "四消", "4 粒相連即可消除"),
	cardTag("drop-increase", "掉落增加", "金幣/物品掉落增加"),
	cardTag("drop-ban", "禁珠", "指定符石不再掉落"),
	// 進攻
	cardTag("direct-damage", "直傷", "無視轉珠直接造成傷害"),
	cardTag("execute", "斬殺（即殺）", "敵方生命力低於指定比例或數值門檻時直接擊殺"),
	cardTag("enemy-hp-drain", "敵方百分比扣血", "直接消耗敵方現有或總生命力指定百分比"),
	cardTag("defense-break", "破防", "無視敵人防禦力"),
	cardTag("damage-up", "增傷", "攻擊力倍化"),
	cardTag("attack-up", "增攻", "隊長技攻擊力倍化"),
	cardTag("king-fist", "界王拳", "自身攻擊力巨幅倍化"),
	cardTag("hp-up", "增血", "生命力倍化"),
	cardTag("recovery-up", "增回", "回復力倍化"),
	cardTag("damage-reduction", "減傷", "所受傷害減少"),
	cardTag("hard-reduction", "硬減傷", "所受傷害減至 0（含%扣血）"),
	cardTag("enemy-skill-dmg-zero", "敵技減傷至 0", "獲得「敵技減傷」至 0（可擋機制消耗類敵技）"),
	cardTag("undying", "意志", "首次致命傷害不死"),
	cardTag("dodge", "迴避", "迴避敵人攻擊"),
	cardTag("heal", "回血", "回復生命力"),
	cardTag("lifesteal", "吸血", "造成傷害轉化為生命力"),
	cardTag("overheal-attack", "溢補攻擊", "回復溢出轉為傷害"),
	cardTag("counterattack", "反擊", "受擊後反打"),
	cardTag("counter-relation-change", "無視屬性相剋", "無視/改變屬性相剋"),
	cardTag("attack-convert-attribute", "攻擊轉屬", "攻擊屬性轉換"),
	cardTag("enemy-vulnerability", "敵方易傷", "敵人受到傷害提高"),
	cardTag("combo-damage-up", "Combo增攻", "Combo 時攻擊力提升"),
	cardTag("combo-recovery-up", "Combo增回", "Combo 時回復力提升"),
	cardTag("damage-inherit", "繼承傷害", "下回合沿用此回合攻擊力"),
	cardTag("resonance", "共鳴", "跟隨最高攻擊力/回復力"),
	cardTag("attack-absorption", "攻擊吸收（招來）", "吸收隊友攻擊力到自身"),
	cardTag("re-burst", "再爆發", "二次爆發"),
	cardTag("trail-convert", "軌跡轉化", "移動軌跡符石轉化"),
	cardTag("extra-hit-water", "水屬追打", "追打水屬性攻擊"),
	cardTag("extra-hit-fire", "火屬追打", "追打火屬性攻擊"),
	cardTag("extra-hit-earth", "木屬追打", "追打木屬性攻擊"),
	cardTag("extra-hit-light", "光屬追打", "追打光屬性攻擊"),
	cardTag("extra-hit-dark", "暗屬追打", "追打暗屬性攻擊"),
	cardTag("extra-hit-none", "無屬追打", "追打無屬性攻擊"),
	cardTag("extra-hit-five", "五屬追打", "五種屬性各追打"),
	cardTag("extra-hit-self", "自身追打", "自身追打"),
	cardTag("extra-hit-team", "全隊追打", "全隊追打"),
	// 狀態施加
	cardTag("enemy-freeze", "凍結敵方", "凍結敵人"),
	cardTag("enemy-ignite", "點燃敵方", "點燃敵人"),
	cardTag("enemy-petrify", "石化敵方", "石化敵人"),
	cardTag("enemy-electrify", "電擊敵方", "電擊敵人"),
	cardTag("parasite", "寄生", "寄生敵人持續傷害並回血"),
	cardTag("poison-enemy", "敵方中毒", "使敵人中毒"),
	cardTag("delay", "延遲", "敵人 CD+1"),
	cardTag("immobilize", "無法行動", "使敵人無法行動"),
	cardTag("charm-enemy", "魅惑敵方", "魅惑敵人"),
	cardTag("stun-enemy", "暈擊敵方", "暈擊敵人"),
	cardTag("nether-control", "冥控敵方", "冥控敵人"),
	cardTag("sleep-enemy", "敵方睡眠", "使敵人睡眠"),
	cardTag("oppress-enemy", "威壓敵方", "威壓敵人"),
	cardTag("bind-enemy", "束縛敵方", "束縛敵人"),
	cardTag("storm-bind", "暴風牽制敵方", "暴風牽制敵人"),
	cardTag("bleed", "敵附刀傷", "附加刀傷"),
	cardTag("enemy-attack-down", "敵方減攻", "降低敵人攻擊力"),
	cardTag("enemy-defense-down", "敵方減防（裝甲破壞）", "掛在敵人身上的負面狀態，減少敵人防禦力或減至 0（若敵人具「無法控制」則無法開技／無效）"),
	cardTag("crit-status", "暴擊狀態", "機率暴擊"),
	cardTag("excited-status", "亢奮", "進入亢奮狀態（解/防異常）"),
	cardTag("status-immune", "免疫中毒", "不受中毒影響"),
	// Combo/節奏
	cardTag("add-combo", "增加Combo", "增加連擊數"),
	cardTag("add-ex-combo", "增加Ex.Combo", "增加 Ex.Combo"),
	cardTag("cd-reduce", "減CD", "減少技能 CD"),
	cardTag("ep-recover", "回EP", "回復 EP"),
	cardTag("ep-cost-reduce", "EP消耗減少", "降低 EP 消耗"),
	cardTag("dragoncore-charge", "龍脈儀蓄能", "儲滿龍脈儀"),
	cardTag("dragoncore-restore", "還原龍脈儀", "還原龍脈儀"),
	cardTag("action-point-up", "行動值提升", "機械族行動值提升"),
	cardTag("transform", "變身", "變身為另一形態"),
	cardTag("combine", "合體", "可以合體"),
	cardTag("devour", "吞併", "吞併相鄰成員"),
	cardTag("shield-refresh", "刷新護盾", "重刷護盾"),
	cardTag("toggle-off", "隨時關閉", "可隨時關閉的持續技"),
	// 無視（盾）
	cardTag("ignore-enhanced-shield", "無視強化盾", "無視強化盾限制"),
	cardTag("ignore-enhanced-break", "無視強化突破", "無視強化突破敵技"),
	cardTag("ignore-accumulated-rune-shield", "無視累積符石盾", "無視累積符石盾"),
	cardTag("ignore-puzzle-shield", "無視拼圖盾", "無視指定形狀盾/拼圖盾"),
	cardTag("ignore-cross-shield", "無視十字盾", "無視十字盾"),
	cardTag("ignore-l-shield", "無視L字盾", "無視 L 字盾"),
	cardTag("ignore-t-shield", "無視T字盾", "無視 T 字盾"),
	cardTag("ignore-number-shield", "無視數字盾", "無視數字盾"),
	cardTag("ignore-fixed-combo-shield", "無視固定連擊盾", "無視固定連擊盾"),
	cardTag("ignore-equal-combo-shield", "無視連擊相等盾", "無視連擊相等盾"),
	cardTag("ignore-combo-seal", "無視連擊法印", "無視連擊法印"),
	cardTag("ignore-attack-count-shield", "無視攻擊次數盾", "無視攻擊次數盾"),
	cardTag("ignore-first-kill-shield", "無視首殺盾", "無視首殺盾"),
	cardTag("ignore-pre-attack-shield", "無視攻前盾", "無視攻前盾"),
	cardTag("ignore-two-attr-shield", "無視二屬盾", "無視二屬盾"),
	cardTag("ignore-three-attr-shield", "無視三屬盾", "無視三屬盾"),
	cardTag("ignore-four-attr-shield", "無視四屬盾", "無視四屬盾"),
	cardTag("ignore-five-attr-shield", "無視五屬盾", "無視五屬盾"),
	cardTag("ignore-reverse-first-clear-shield", "無視反首消盾", "無視反首消盾"),
	cardTag("ignore-full-first-clear-shield", "無視全首消盾", "無視全首消盾"),
	cardTag("ignore-first-clear-full-board-shield", "無視首消全版盾", "無視首消全版盾"),
	cardTag("ignore-first-clear-group-attr-shield", "無視首消組數屬性盾", "無視首消組數屬性盾"),
	cardTag("ignore-first-clear-same-type-shield", "無視首消相同種類盾", "無視首消相同種類盾"),
	cardTag("ignore-first-clear-different-type-shield", "無視首消不同種類盾", "無視首消不同種類盾"),
	cardTag("ignore-chase-zero", "無視追擊零化", "無視追擊零化"),
	cardTag("ignore-force-mark", "無視力的印記", "無視力的印記"),
	cardTag("ignore-yang-qi", "無視陽之氣", "無視陽之氣"),
	cardTag("ignore-flame-qi", "無視炎之氣", "無視炎之氣"),
	cardTag("ignore-thunder-qi", "無視雷之氣", "無視雷之氣"),
	cardTag("ignore-instant-eternal", "無視即效永生", "無視即效永生"),
	cardTag("ignore-blessing-law", "無視佑律", "無視佑律"),
	cardTag("ignore-buff-strip", "無視附加消除", "無視附加消除"),
	cardTag("ignore-rune-ban", "無視符石禁消", "無視符石禁消"),
	cardTag("ignore-first-clear-only", "無視只能首消", "無視只能首消符石"),
	cardTag("ignore-stone-prison", "無視石牢", "無視石牢"),
	cardTag("ignore-heal-reversal", "無視回復顛倒", "無視回復顛倒"),
	cardTag("ignore-corrosion", "無視腐化", "無視腐化"),
	cardTag("ignore-evil-rune", "無視邪惡符石", "無視邪惡符石"),
	cardTag("ignore-blood-pierce-rune", "無視刺血符石", "無視刺血符石"),
	cardTag("ignore-burning", "無視燃燒", "無視燃燒"),
	cardTag("ignore-sticky-corrode", "無視黏腐", "無視黏腐"),
	cardTag("ignore-electrified-rune", "無視電擊", "無視電擊"),
	cardTag("ignore-storm", "無視暴風", "無視暴風"),
	cardTag("ignore-shot", "無視射擊", "無視射擊"),
	cardTag("ignore-miasma", "無視瘴氣", "無視瘴氣"),
	cardTag("ignore-blackhole", "無視黑洞", "無視黑洞"),
	cardTag("ignore-per-step-damage", "無視一步一傷", "無視一步一傷"),
	cardTag("ignore-scorching-terrain", "無視灼熱地型", "無視灼熱地型"),
	cardTag("ignore-flame-terrain", "無視火焰地型", "無視火焰地型"),
	cardTag("ignore-bloodbath-terrain", "無視血浴地型", "無視血浴地型"),
	cardTag("ignore-time-shrink-terrain", "無視縮時地型", "無視縮時地型"),
	cardTag("ignore-character-rune-terrain", "無視角色符石地型", "無視角色符石地型"),
	cardTag("ignore-defense-terrain", "無視防禦地型", "無視防禦地型"),
	cardTag("ignore-enemy-damage-reduction", "無視敵身／減傷狀態", "無視敵人身上的減傷／減傷狀態"),
	cardTag("ignore-damage-reduction-resistance", "無視減傷抗性", "無視減傷抗性"),
	cardTag("ignore-skill-hp-cost", "無視開技扣血", "無視開技扣血"),
	cardTag("ignore-ability-point-cost", "無視能力點消耗", "無視能力點消耗"),
	cardTag("ignore-two-phase-cost", "無視兩相消耗", "無視兩相消耗"),
	cardTag("ignore-holy-fruit", "無視聖果敵技", "無視「不朽聖果」及「毒蝕聖果」敵技"),
	cardTag("ignore-traffic-light", "無視紅綠燈", "無視紅綠燈"),
	cardTag("ignore-step-limit", "無視步數限制", "無視步數限制"),
	cardTag("ignore-shadow-shift", "無視移形換影", "無視移形換影"),
	cardTag("ignore-percent-shield", "無視%數盾", "無視%數盾"),
	cardTag("ignore-start-end", "無視起結有序", "無視起結有序（始終盾）"),
	cardTag("ignore-multiplier-and-enemy-skill", "無視加乘及敵人技能", "此傷害無視加乘及敵人技能"),
	cardTag("ignore-status-slot-damage-down", "無視效果欄狀態減攻", "無視效果欄狀態減攻"),
	cardTag("unlock", "解鎖", "解除被封鎖的技能"),
	cardTag("lock-protect", "防鎖", "不會被封鎖"),
	// 處理/解除
	cardTag("weathered-rune-handle", "風化符石處理", "清除/轉化風化符石"),
	cardTag("electrified-rune-handle", "電擊符石處理", "清除/轉化電擊符石"),
	cardTag("petrified-rune-handle", "石化符石處理", "清除/轉化石符石"),
	cardTag("frozen-rune-handle", "凍結符石處理", "清除/轉化凍結符石"),
	cardTag("weakened-rune-handle", "弱化符石處理", "清除/轉化弱化符石"),
	cardTag("blood-rune-handle", "化血符石處理", "清除/轉化化血符石"),
	cardTag("condensed-rune-handle", "凝結符石處理", "清除/轉化凝結符石"),
	cardTag("bomb-rune-handle", "爆破炸彈處理", "清除/引爆爆破炸彈"),
	cardTag("foam-rune-handle", "泡沫符石處理", "清除泡沫符石"),
	cardTag("crack-restore", "碎裂還原", "還原碎裂"),
	cardTag("blackwhite-restore", "黑白還原", "還原黑白符石"),
	cardTag("poison-protect", "防毒", "不受中毒影響"),
	cardTag("counter-protect", "防反擊", "防止反擊"),
	cardTag("feedback-protect", "防反饋", "防止反饋"),
	cardTag("shock-protect", "防觸電", "防止觸電"),
	cardTag("dark-protect", "防漆黑", "防止漆黑"),
	cardTag("fatigue-remove", "解除疲憊", "解除疲憊狀態"),
	cardTag("sleep-remove", "解除休眠", "解除休眠狀態"),
	cardTag("wind-pressure-remove", "解除風壓", "解除風壓狀態"),
	cardTag("paralysis-remove", "解除麻痺", "解除麻痺狀態"),
	cardTag("silence-remove", "解除沉默", "解除沉默狀態"),
	cardTag("pulse-seal-remove", "解除封脈", "解除封脈狀態"),
	cardTag("selfdestruct-remove", "解除自爆", "解除自爆"),
	cardTag("hp-prison-remove", "解除血量囚錮", "解除血量囚錮"),
	cardTag("countdown-remove", "解除終結倒數", "解除終結倒數"),
	cardTag("death-cycle-remove", "解除殞命輪迴", "解除殞命輪迴"),
	cardTag("death-cycle-protect", "防殞命輪迴", "防止殞命輪迴"),
	cardTag("stone-prison-remove", "解除石牢", "解除石牢"),
	cardTag("buoy-remove", "解除起動浮標", "解除起動浮標"),
	cardTag("storm-remove", "解除暴風", "解除暴風"),
	cardTag("shot-remove", "解除射擊", "解除射擊"),
	cardTag("barrier-remove", "解除結界地型", "解除結界地型"),
	cardTag("light-prison-remove", "解除連環光牢", "解除連環光牢"),
	cardTag("confined-remove", "解除幽閉空間", "解除幽閉空間"),
	cardTag("fog-remove", "解除迷霧", "解除迷霧"),
	cardTag("stealth-remove", "解除隱身", "解除隱身"),
	cardTag("decay-resistance", "崩壞值抗性", "減緩崩壞值累積"),
	cardTag("rust-resistance", "鏽化值抗性", "減緩鏽化值累積"),
	cardTag("chaos-resistance", "混沌值抗性", "減緩混沌值累積"),
	// 隊長技
	cardTag("single-to-all", "單體轉全體", "單體攻擊轉化為全體攻擊"),
	cardTag("max-hp-reduce", "總血量減少", "總生命力減少（負面）"),
	cardTag("self-attack-down", "我方減攻", "我方攻擊力減少（負面）"),
	cardTag("self-recovery-down", "我方減回", "我方回復力減少（負面）"),
	cardTag("self-hp-drain", "我方扣血", "扣除總生命力（負面）"),
	cardTag("self-incoming-damage-up", "我方受傷增加", "受到的傷害增加（負面）"),
	cardTag("member-attack-restrict", "限制成員攻擊", "成員無法發動攻擊（負面）"),
	cardTag("shield", "護盾", "獲得護盾"),
	cardTag("crit", "爆擊", "爆擊"),
	cardTag("guaranteed-drop-water", "強制掉水", "消除後必掉水符石"),
	cardTag("guaranteed-drop-fire", "強制掉火", "消除後必掉火符石"),
	cardTag("guaranteed-drop-earth", "強制掉木", "消除後必掉木符石"),
	cardTag("guaranteed-drop-light", "強制掉光", "消除後必掉光符石"),
	cardTag("guaranteed-drop-dark", "強制掉暗", "消除後必掉暗符石"),
	cardTag("guaranteed-drop-heart", "強制掉心", "消除後必掉心符石"),
}

// familyTags 把家族登錄表轉為標籤定義列。
func familyTags() []model.Tag {
	out := make([]model.Tag, 0, len(EnemyFamilies))
	for _, f := range EnemyFamilies {
		out = append(out, model.Tag{
			Slug:        f.Slug,
			Name:        f.Name,
			Kind:        "enemy",
			Family:      f.Name,
			Description: f.Mechanic,
			Counters:    f.Counters,
			Src:         "taxonomy",
		})
	}
	return out
}

// Taxonomy 是內建標籤體系：敵技家族（含解盾 counters）＋卡片標籤定義。
var Taxonomy = append(familyTags(), CardTagDefs...)
