// 組隊分析（健檢中心分頁）：確定性簡報，不做 LLM 生成。
// 四段：關卡需求（逐波敵人＋敵技＋解盾）、我的背包可出隊伍、巴哈攻略劇本、可複製提示詞。
package httpapi

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Miku0139oao/tos-auto/internal/auth"
	"github.com/Miku0139oao/tos-auto/internal/checkup"
	"github.com/Miku0139oao/tos-auto/internal/db"
	"github.com/Miku0139oao/tos-auto/internal/toolapi"
)

// popularCacheTTL：全體熱門隊長是全域統計，快取 1 小時避免每次開頁打官方 API。
const popularCacheTTL = time.Hour

// popularLeaderIDs 取得（快取的）熱門隊長卡片編號。
func (s *Server) popularLeaderIDs(ctx context.Context) []int64 {
	s.popularMu.Lock()
	if len(s.popularIDs) > 0 && s.now().Sub(s.popularAt) < popularCacheTTL {
		ids := append([]int64(nil), s.popularIDs...)
		s.popularMu.Unlock()
		return ids
	}
	s.popularMu.Unlock()
	cctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	leaders, err := checkup.NewClient().PopularLeaders(cctx)
	if err != nil {
		return nil
	}
	sort.SliceStable(leaders, func(i, j int) bool { return leaders[i].Rank < leaders[j].Rank })
	ids := make([]int64, 0, len(leaders))
	for _, l := range leaders {
		ids = append(ids, l.CardID)
	}
	s.popularMu.Lock()
	s.popularIDs = ids
	s.popularAt = s.now()
	s.popularMu.Unlock()
	return append([]int64(nil), ids...)
}

// handleCheckupAnalysis 顯示組隊分析頁；stage 為關卡名稱或編號。
func (s *Server) handleCheckupAnalysis(w http.ResponseWriter, r *http.Request, u auth.User, _ string) {
	stageArg := strings.TrimSpace(r.URL.Query().Get("stage"))
	d := pageData{Title: "組隊分析", User: &u, Section: "checkup"}
	analysis := &analysisView{StageArg: stageArg}
	d.Analysis = analysis
	b, _ := s.db.GetCheckupBinding(u.ID)
	d.CheckupBound = b != nil
	var prof *db.CheckupProfile
	if b != nil {
		prof, _ = s.db.CheckupProfile(b.UID)
		analysis.Bound = true
		if prof != nil {
			analysis.CardCount = len(prof.Cards)
			analysis.CopyCount = prof.Copies
			for _, c := range prof.Cards {
				if c.LevelMax {
					analysis.LevelMax++
				}
			}
		}
	}

	if stageArg != "" {
		// 帳號中心內部查詢另設 60 次/分（不計 MCP 每日配額）。
		if !s.limiter.Allow("checkup-op:"+strconv.FormatInt(u.ID, 10), 1, 60) {
			d.Error = "操作過於頻繁，請稍後再試。"
			s.populateAccountStats(u, &d)
			s.renderPage(w, r, http.StatusTooManyRequests, tmplAnalysis, d)
			return
		}
		api := s.baseAPI.ForUser(u.ID, toolapi.DefaultLimits)
		stages, err := api.Stage(stageArg, 1)
		if err != nil || len(stages) == 0 {
			d.Error = fmt.Sprintf("找不到關卡「%s」；請改用關卡名稱或編號再試。", stageArg)
		} else {
			sv := stages[0]
			analysis.Stage = &analysisStageView{
				Name:     sv.Stage.Name,
				Category: sv.Stage.Category,
				Limit:    sv.Stage.LimitText,
			}
			skillSet := map[string]bool{}
			for _, wv := range sv.Waves {
				row := analysisWaveView{
					Round:  wv.Round,
					Enemy:  wv.EnemyName,
					Attr:   wv.Attr,
					HP:     wv.HP,
					CD:     wv.CD,
					Skills: append([]string(nil), wv.ESNames...),
				}
				analysis.Stage.Waves = append(analysis.Stage.Waves, row)
				for _, es := range wv.ESNames {
					skillSet[es] = true
				}
			}
			// 敵技 → 解盾：逐一查標籤對策（上限避免頁面過重）。
			var skillNames []string
			for name := range skillSet {
				skillNames = append(skillNames, name)
			}
			sort.Strings(skillNames)
			if len(skillNames) > 12 {
				skillNames = skillNames[:12]
			}
			for _, name := range skillNames {
				cv, err := api.Counters(name, 2)
				if err != nil || cv == nil || len(cv.Matches) == 0 {
					continue
				}
				row := analysisCounterView{Skill: name}
				for _, m := range cv.Matches {
					row.Tags = append(row.Tags, m.Tag.Name)
					var cards []string
					for _, list := range m.CounterCards {
						if len(list) > 0 && list[0].Name != "" {
							cards = append(cards, list[0].Name)
						}
						if len(cards) >= 3 {
							break
						}
					}
					if len(cards) > 0 {
						row.Examples = append(row.Examples, cards...)
					}
				}
				if len(row.Tags) > 0 {
					analysis.Counters = append(analysis.Counters, row)
				}
			}

			// (b) 我的背包：極限通關彙整比對
			if prof != nil {
				teams, _ := s.db.ExtremeTeamsForStage(sv.Stage.ID)
				if len(teams) > 0 {
					owned := checkup.OwnedByCardID(prof.Cards)
					buildable, lacking := checkup.RankStage(teams, owned, 2)
					sort.SliceStable(buildable, func(i, j int) bool { return buildable[i].FullTeams > buildable[j].FullTeams })
					if len(buildable) > 8 {
						buildable = buildable[:8]
					}
					for _, g := range buildable {
						analysis.Buildable = append(analysis.Buildable, analysisLeaderView{
							Name: g.LeaderName, Full: g.FullTeams, Total: g.TotalTeams,
						})
					}
					if len(lacking) > 8 {
						lacking = lacking[:8]
					}
					for _, g := range lacking {
						lv := analysisLeaderView{Name: g.LeaderName, Full: g.FullTeams, Total: g.TotalTeams}
						for _, ref := range g.Best.Required {
							if !ref.Owned {
								lv.Missing = append(lv.Missing, ref.Name)
							}
						}
						if len(lv.Missing) > 6 {
							lv.Missing = lv.Missing[:6]
						}
						analysis.Lacking = append(analysis.Lacking, lv)
					}
				}
			}

			// 熱門隊長（全域統計；快取 1 小時）
			if ids := s.popularLeaderIDs(r.Context()); len(ids) > 0 {
				if len(ids) > 10 {
					ids = ids[:10]
				}
				if briefs, err := s.db.CardsByIDs(ids); err == nil {
					for i, id := range ids {
						if cb, ok := briefs[id]; ok {
							analysis.Popular = append(analysis.Popular, fmt.Sprintf("%d. %s", i+1, cb.Name))
						}
					}
				}
			}

			// (c) 巴哈攻略劇本：本機語料，GP 最高前 5
			if hits, _, err := api.ForumSearch(sv.Stage.Name, "", 30); err == nil {
				sort.SliceStable(hits, func(i, j int) bool { return hits[i].GP > hits[j].GP })
				if len(hits) > 5 {
					hits = hits[:5]
				}
				for _, h := range hits {
					analysis.Forums = append(analysis.Forums, analysisForumView{
						Title: h.Title, GP: h.GP, Replies: h.Replies, URL: h.URL, Snippet: h.Snippet,
					})
				}
			}

			// (d) 一鍵複製提示詞
			analysis.Prompt = buildTeamPrompt(analysis)
		}
	}
	s.populateAccountStats(u, &d)
	s.renderPage(w, r, http.StatusOK, tmplAnalysis, d)
}

// buildTeamPrompt 組出可貼到 Claude／Codex／chat 的提示詞（含關卡、持有、缺卡與劇本連結）。
func buildTeamPrompt(a *analysisView) string {
	var b strings.Builder
	fmt.Fprintf(&b, "請幫我在神魔之塔組隊。關卡：%s", a.Stage.Name)
	if a.Stage.Category != "" {
		fmt.Fprintf(&b, "（%s）", a.Stage.Category)
	}
	b.WriteString("\n\n【關卡需求】\n")
	for _, w := range a.Stage.Waves {
		if w.Enemy == "" && len(w.Skills) == 0 {
			continue
		}
		fmt.Fprintf(&b, "- 第 %s 波：%s", w.Round, w.Enemy)
		if len(w.Skills) > 0 {
			fmt.Fprintf(&b, "（敵技：%s）", strings.Join(w.Skills, "、"))
		}
		b.WriteString("\n")
	}
	if len(a.Counters) > 0 {
		b.WriteString("\n【解盾對策】\n")
		for _, c := range a.Counters {
			fmt.Fprintf(&b, "- %s → %s", c.Skill, strings.Join(c.Tags, "、"))
			if len(c.Examples) > 0 {
				fmt.Fprintf(&b, "（例：%s）", strings.Join(c.Examples, "、"))
			}
			b.WriteString("\n")
		}
	}
	if a.Bound {
		fmt.Fprintf(&b, "\n【我的背包】共 %d 張卡、滿等 %d 張。\n", a.CardCount, a.LevelMax)
		if len(a.Buildable) > 0 {
			b.WriteString("可直接組出的彙整隊伍（隊長：完整隊數/總隊數）：\n")
			for _, l := range a.Buildable {
				fmt.Fprintf(&b, "- %s：%d/%d\n", l.Name, l.Full, l.Total)
			}
		}
		if len(a.Lacking) > 0 {
			b.WriteString("缺卡較少的候選（缺：卡名）：\n")
			for _, l := range a.Lacking {
				fmt.Fprintf(&b, "- %s（缺 %s）\n", l.Name, strings.Join(l.Missing, "、"))
			}
		}
	} else {
		b.WriteString("\n【我的背包】未綁定健檢中心（請以我提供的卡池為準）。\n")
	}
	if len(a.Forums) > 0 {
		b.WriteString("\n【參考劇本（巴哈，GP 最高）】\n")
		for _, f := range a.Forums {
			fmt.Fprintf(&b, "- %s（GP %d）%s\n", f.Title, f.GP, f.URL)
		}
	}
	b.WriteString("\n請依上述資訊建議 1–3 隊，說明每隊的解盾手段與替代卡；若缺關鍵卡請標明。")
	return b.String()
}
