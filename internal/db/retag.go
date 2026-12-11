package db

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/Miku0139oao/tos-auto/internal/model"
	"github.com/Miku0139oao/tos-auto/internal/parser"
)

// RetagOptions 控制離線全量重打標（retag）的範圍與演練模式。
type RetagOptions struct {
	DryRun         bool
	SkipFTS        bool
	SkipTeamSkills bool
}

// RetagSummary 是離線全量重打標的結果統計。
type RetagSummary struct {
	TagsUpserted       int  `json:"tags_upserted"`
	SkillsScanned      int  `json:"skills_scanned"`
	SkillTagsWritten   int  `json:"skill_tags_written"`
	CardsScanned       int  `json:"cards_scanned"`
	CardTagsWritten    int  `json:"card_tags_written"`
	TeamSkillsScanned  int  `json:"team_skills_scanned"`
	TeamSkillsEnriched int  `json:"team_skills_enriched"`
	FTSRefreshed       int  `json:"fts_refreshed"`
	DryRun             bool `json:"dry_run"`
}

// RetagAll 依目前 parser.Taxonomy 與 rules 離線重算資料庫內所有技能、卡片標籤、
// 隊伍技標籤補齊與全文索引（不需重新爬取維基）。
func (d *DB) RetagAll(opt RetagOptions) (RetagSummary, error) {
	var sum RetagSummary
	sum.DryRun = opt.DryRun

	tagNameBySlug := make(map[string]string, len(parser.Taxonomy))
	for _, t := range parser.Taxonomy {
		if t.Name != "" {
			tagNameBySlug[t.Slug] = t.Name
		} else {
			tagNameBySlug[t.Slug] = t.Slug
		}
	}

	// 1) 讀取全部技能並計算標籤（須先關閉 rows，避開 MaxOpenConns(1) 死鎖）
	type skillRow struct {
		id     int64
		name   string
		kind   string
		effect string
		detail string
		family string
		tags   []string
	}
	var skills []skillRow
	skillEffectByKind := map[[2]string]string{}
	skillEffectAny := map[string]string{}
	extraEnemyTagsMap := map[string]model.Tag{}

	sRows, err := d.sql.Query(`SELECT id, name, kind, effect, detail, family FROM skills ORDER BY id`)
	if err != nil {
		return sum, fmt.Errorf("讀取 skills: %w", err)
	}
	for sRows.Next() {
		var sr skillRow
		if err := sRows.Scan(&sr.id, &sr.name, &sr.kind, &sr.effect, &sr.detail, &sr.family); err != nil {
			sRows.Close()
			return sum, err
		}
		switch sr.kind {
		case "enemy":
			sr.tags = parser.DetectFamilies(sr.name, sr.family, sr.effect+"\n"+sr.detail)
			for _, t := range parser.EnemySkillRules.Extract(sr.name + "\n" + sr.effect + "\n" + sr.detail) {
				sr.tags = appendUniqueStrSlice(sr.tags, t)
			}
			fam := strings.TrimSpace(sr.family)
			if fam != "" && !strings.ContainsAny(fam, "/{}") &&
				!strings.HasPrefix(fam, "Template:") && parser.LinkFamilySlug(fam) == "" {
				sr.tags = appendUniqueStrSlice(sr.tags, fam)
				if _, ok := extraEnemyTagsMap[fam]; !ok {
					extraEnemyTagsMap[fam] = model.Tag{Slug: fam, Name: fam, Kind: "enemy", Family: fam, Src: "wiki"}
				}
			}
		case "leader":
			sr.tags = parser.LeaderSkillRules.Extract(sr.effect)
		default:
			sr.tags = parser.ActiveSkillRules.Extract(sr.effect)
		}
		sum.SkillTagsWritten += len(sr.tags)
		if sr.effect != "" {
			k := [2]string{sr.name, sr.kind}
			if _, ok := skillEffectByKind[k]; !ok {
				skillEffectByKind[k] = sr.effect
			}
			if sr.kind == "active" || sr.kind == "leader" || sr.kind == "combo" {
				if _, ok := skillEffectAny[sr.name]; !ok {
					skillEffectAny[sr.name] = sr.effect
				}
			}
		}
		skills = append(skills, sr)
	}
	if err := sRows.Err(); err != nil {
		sRows.Close()
		return sum, err
	}
	sRows.Close()
	sum.SkillsScanned = len(skills)

	// 2) 讀取隊伍技並以 parser.TeamSkillTags 補齊漏標標籤＋建 FTS 文字
	type tsUpdate struct {
		cardID    int
		seq       int
		skillTags string
	}
	var tsUpdates []tsUpdate
	teamFTSByCard := map[int][]string{}
	if !opt.SkipTeamSkills {
		tRows, err := d.sql.Query(`SELECT card_id, seq, description, skill_tags FROM team_skills ORDER BY card_id, seq`)
		if err == nil {
			for tRows.Next() {
				var cid, seq int
				var desc, stags string
				if err := tRows.Scan(&cid, &seq, &desc, &stags); err != nil {
					tRows.Close()
					return sum, err
				}
				sum.TeamSkillsScanned++
				merged, changed := mergeTeamSkillTags(stags, parser.TeamSkillTags(desc), tagNameBySlug)
				if changed {
					tsUpdates = append(tsUpdates, tsUpdate{cardID: cid, seq: seq, skillTags: merged})
				}
				if desc != "" {
					teamFTSByCard[cid] = append(teamFTSByCard[cid], desc)
				}
				if merged != "" {
					teamFTSByCard[cid] = append(teamFTSByCard[cid], merged)
				}
			}
			if err := tRows.Err(); err != nil {
				tRows.Close()
				return sum, err
			}
			tRows.Close()
		}
	}
	sum.TeamSkillsEnriched = len(tsUpdates)

	// 3) 讀取全部卡片，計算主動＋隊長＋昇華標籤，並組完整 FTS 文本（含技能＋隊伍技＋中文標籤名）
	type cardRow struct {
		id      int
		name    string
		tags    []string
		ftsBody string
	}
	var cards []cardRow
	cRows, err := d.sql.Query(`SELECT id, name, attr, race, series, source, COALESCE(active_skill,''), active_skill2, COALESCE(leader_skill,''), refine FROM cards ORDER BY id`)
	if err != nil {
		return sum, fmt.Errorf("讀取 cards: %w", err)
	}
	lookupEffect := func(name, kind string) string {
		name = strings.TrimSpace(name)
		if name == "" {
			return ""
		}
		if e := skillEffectByKind[[2]string{name, kind}]; e != "" {
			return e
		}
		if e := skillEffectAny[name]; e != "" {
			return e
		}
		if i := strings.IndexByte(name, '/'); i > 0 {
			base := strings.TrimSpace(name[:i])
			if e := skillEffectByKind[[2]string{base, kind}]; e != "" {
				return e
			}
			return skillEffectAny[base]
		}
		return ""
	}
	for cRows.Next() {
		var (
			id                                                   int
			name, attr, race, series, source, a1, a2, l1, refine string
		)
		if err := cRows.Scan(&id, &name, &attr, &race, &series, &source, &a1, &a2, &l1, &refine); err != nil {
			cRows.Close()
			return sum, err
		}
		var activeTexts, leaderTexts []string
		e1 := lookupEffect(a1, "active")
		if e1 != "" {
			activeTexts = append(activeTexts, e1)
		}
		e2 := lookupEffect(a2, "active")
		if e2 != "" {
			activeTexts = append(activeTexts, e2)
		}
		el := lookupEffect(l1, "leader")
		if el != "" {
			leaderTexts = append(leaderTexts, el)
		}
		activeTexts = append(activeTexts, parseRefineEffects(refine)...)

		cTags := parser.ActiveSkillRules.Extract(strings.Join(activeTexts, "\n"))
		for _, t := range parser.LeaderSkillRules.Extract(strings.Join(leaderTexts, "\n")) {
			cTags = appendUniqueStrSlice(cTags, t)
		}
		sum.CardTagsWritten += len(cTags)

		ftsParts := []string{name, series, attr, race, source}
		ftsParts = append(ftsParts, activeTexts...)
		ftsParts = append(ftsParts, leaderTexts...)
		ftsParts = append(ftsParts, teamFTSByCard[id]...)
		for _, tg := range cTags {
			if nm, ok := tagNameBySlug[tg]; ok && nm != "" {
				ftsParts = append(ftsParts, nm)
			}
		}
		cards = append(cards, cardRow{
			id:      id,
			name:    name,
			tags:    cTags,
			ftsBody: strings.Join(ftsParts, " "),
		})
	}
	if err := cRows.Err(); err != nil {
		cRows.Close()
		return sum, err
	}
	cRows.Close()
	sum.CardsScanned = len(cards)
	sum.TagsUpserted = len(parser.Taxonomy) + len(extraEnemyTagsMap)

	if opt.DryRun {
		return sum, nil
	}

	// 4) 單一交易內原子更新 tags / skill_tags / team_skills / card_tags / fts
	err = d.Tx(func(tx *sql.Tx) error {
		for _, t := range parser.Taxonomy {
			counters := "[]"
			if len(t.Counters) > 0 {
				b, merr := json.Marshal(t.Counters)
				if merr != nil {
					return merr
				}
				counters = string(b)
			}
			if _, err := tx.Exec(`
INSERT INTO tags(slug, name, kind, family, description, counters, src)
VALUES (?,?,?,?,?,?,?)
ON CONFLICT(slug) DO UPDATE SET
  name=excluded.name, kind=excluded.kind, family=excluded.family,
  description=excluded.description, counters=excluded.counters, src=excluded.src`,
				t.Slug, t.Name, t.Kind, t.Family, t.Description, counters, t.Src); err != nil {
				return err
			}
		}
		for _, t := range extraEnemyTagsMap {
			if _, err := tx.Exec(`
INSERT OR IGNORE INTO tags(slug, name, kind, family, description, counters, src)
VALUES (?,?,?,?,?,?,?)`, t.Slug, t.Name, t.Kind, t.Family, t.Description, "[]", t.Src); err != nil {
				return err
			}
		}
		// 清理已被策展家族收編的舊 wiki 自動標籤（避免出現同名重複 tag，例如「隱身:wiki」vs「stealth:taxonomy」）
		curatedEnemyNames := map[string]bool{}
		for _, t := range parser.Taxonomy {
			if t.Kind == "enemy" && t.Name != "" {
				curatedEnemyNames[t.Name] = true
			}
		}
		if wRows, err := tx.Query(`SELECT slug, name FROM tags WHERE kind = 'enemy' AND src = 'wiki'`); err == nil {
			var staleSlugs []string
			for wRows.Next() {
				var slug, nm string
				if wRows.Scan(&slug, &nm) == nil {
					if parser.LinkFamilySlug(slug) != "" || parser.LinkFamilySlug(nm) != "" || curatedEnemyNames[nm] {
						staleSlugs = append(staleSlugs, slug)
					}
				}
			}
			wRows.Close()
			for _, st := range staleSlugs {
				if _, err := tx.Exec(`DELETE FROM tags WHERE slug = ?`, st); err != nil {
					return err
				}
			}
		}

		delSkillTag, err := tx.Prepare(`DELETE FROM skill_tags WHERE skill_id = ?`)
		if err != nil {
			return err
		}
		defer delSkillTag.Close()
		insSkillTag, err := tx.Prepare(`INSERT OR IGNORE INTO skill_tags(skill_id, tag) VALUES(?, ?)`)
		if err != nil {
			return err
		}
		defer insSkillTag.Close()
		for _, sr := range skills {
			if _, err := delSkillTag.Exec(sr.id); err != nil {
				return err
			}
			for _, tg := range sr.tags {
				if _, err := insSkillTag.Exec(sr.id, tg); err != nil {
					return err
				}
			}
			if !opt.SkipFTS {
				if err := refreshFTS(tx, "skill", sr.id, sr.name, sr.name+" "+sr.family+" "+sr.effect+" "+sr.detail); err != nil {
					return err
				}
				sum.FTSRefreshed++
			}
		}

		if len(tsUpdates) > 0 {
			updTS, err := tx.Prepare(`UPDATE team_skills SET skill_tags = ? WHERE card_id = ? AND seq = ?`)
			if err != nil {
				return err
			}
			defer updTS.Close()
			for _, u := range tsUpdates {
				if _, err := updTS.Exec(u.skillTags, u.cardID, u.seq); err != nil {
					return err
				}
			}
		}

		delCardTag, err := tx.Prepare(`DELETE FROM card_tags WHERE card_id = ?`)
		if err != nil {
			return err
		}
		defer delCardTag.Close()
		insCardTag, err := tx.Prepare(`INSERT OR IGNORE INTO card_tags(card_id, tag) VALUES(?, ?)`)
		if err != nil {
			return err
		}
		defer insCardTag.Close()
		for _, cr := range cards {
			if _, err := delCardTag.Exec(cr.id); err != nil {
				return err
			}
			for _, tg := range cr.tags {
				if _, err := insCardTag.Exec(cr.id, tg); err != nil {
					return err
				}
			}
			if !opt.SkipFTS {
				if err := refreshFTS(tx, "card", int64(cr.id), cr.name, cr.ftsBody); err != nil {
					return err
				}
				sum.FTSRefreshed++
			}
		}
		return nil
	})
	return sum, err
}

func mergeTeamSkillTags(existing string, extractedSlugs []string, slugToName map[string]string) (string, bool) {
	seen := map[string]bool{}
	var parts []string
	for _, p := range strings.Split(existing, ",") {
		p = strings.TrimSpace(p)
		if p == "" || seen[p] {
			continue
		}
		seen[p] = true
		parts = append(parts, p)
	}
	changed := false
	for _, slug := range extractedSlugs {
		label := slugToName[slug]
		if label == "" {
			label = slug
		}
		if seen[label] {
			continue
		}
		seen[label] = true
		parts = append(parts, label)
		changed = true
	}
	if !changed {
		return existing, false
	}
	return strings.Join(parts, ","), true
}

func parseRefineEffects(refineJSON string) []string {
	if refineJSON == "" || refineJSON == "[]" {
		return nil
	}
	var entries []struct {
		Effect string `json:"effect"`
	}
	if err := json.Unmarshal([]byte(refineJSON), &entries); err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		if strings.TrimSpace(e.Effect) != "" {
			out = append(out, e.Effect)
		}
	}
	return out
}

func appendUniqueStrSlice(list []string, v string) []string {
	v = strings.TrimSpace(v)
	if v == "" {
		return list
	}
	for _, x := range list {
		if x == v {
			return list
		}
	}
	return append(list, v)
}
