package shell

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/command"

	"github.com/Zker67/pro-memory/gui/kit"
	"github.com/Zker67/pro-memory/gui/model"
	"github.com/Zker67/pro-memory/gui/views/memories"
	"github.com/Zker67/pro-memory/pkg/app"
)

type paletteQuery struct {
	text, source string
}

func parsePalette(text, source string) paletteQuery {
	text = strings.TrimSpace(text)
	if source == "" && text != "" {
		switch text[0] {
		case '>':
			return paletteQuery{strings.TrimSpace(text[1:]), "command"}
		case '#':
			return paletteQuery{strings.TrimSpace(text[1:]), "project"}
		}
	}
	return paletteQuery{text, source}
}

func (q paletteQuery) localOnly() bool { return q.source == "project" || q.source == "command" }

type paletteRequest struct {
	paletteQuery
	workspace memories.SearchWorkspace
	revision  int
}

type paletteRow struct {
	command.Item
	agent, icon string
	target      *model.Target
}

type paletteResults struct {
	query            paletteQuery
	matches          []paletteRow
	facts            []app.Fact
	loading, partial bool
}

// Watch owns the delay and both readers. Cleanup cancels them on a change of
// query, type, workspace, revision or visibility, including queued UI posts.
func watchResults(m *model.Model, open *ui.Signal[bool], query func() paletteQuery) *ui.Signal[paletteResults] {
	c, svc := ui.Current(), m.Svc
	results := ui.NewSignalFunc(paletteResults{}, nil)
	var generation int
	ui.Watch(func() paletteRequest {
		if !open.Get() {
			return paletteRequest{}
		}
		q := query()
		if q.text == "" || q.localOnly() || app.ExactQueryProblem(q.text) != "" {
			return paletteRequest{}
		}
		return paletteRequest{q, memories.CurrentWorkspace(m), m.Revision.Get()}
	}, func(r, _ paletteRequest) {
		results.Set(paletteResults{query: r.paletteQuery, loading: r.text != ""})
		if r.text == "" {
			return
		}
		generation++
		seq := generation
		ctx, cancel := context.WithCancel(context.Background())
		timer := c.After(250*time.Millisecond, func() {
			// Only aggregate mode includes the original cross-project fact
			// shortcuts. Restricting the source uses the full search's scope.
			if r.source == "" {
				kit.Async(c, func() (app.FactPage, error) {
					return svc.QueryFacts(ctx, app.FactQuery{View: app.ViewAll, Text: r.text, Sort: app.SortRelevance, Limit: 15})
				}, func(page app.FactPage, err error) {
					if ctx.Err() != nil || err != nil {
						return
					}
					data := results.Peek()
					data.facts = page.Facts
					results.Set(data)
				})
			}
			kit.Async(c, func() (app.SharedFindPage, error) {
				api, err := r.workspace.Open(svc)
				if err != nil {
					return app.SharedFindPage{}, err
				}
				q := app.SharedFindInput{Query: r.text, Source: r.source, Scope: "project", Limit: 6}
				if r.workspace.Key == "" && q.Source == "history" {
					return app.SharedFindPage{}, nil
				}
				return api.WithHistoryScope(q.Scope).WithNativeScope(q.Scope).Find(ctx, q)
			}, func(page app.SharedFindPage, err error) {
				if ctx.Err() != nil {
					return
				}
				data := results.Peek()
				data.loading, data.partial = false, err != nil || len(page.Unavailable) > 0
				if err == nil {
					for i, hit := range page.Items {
						title, detail := memories.SearchCaption(hit, func(key string) string {
							if key == "" {
								return "全局"
							}
							return m.ScopeName(key)
						})
						target := r.workspace.SearchTarget(r.text, r.source, hit)
						item := command.Item{ID: fmt.Sprintf("match:%d:%d", seq, i), Title: clip(title, 55), Detail: detail}
						data.matches = append(data.matches, paletteRow{Item: item, agent: hit.Agent, icon: sourceIcon(hit.Source), target: &target})
					}
				}
				results.Set(data)
			})
		})
		ui.OnCleanup(func() { cancel(); timer() })
	})
	return results
}

func (data paletteResults) appendFacts(out []paletteRow, m *model.Model) []paletteRow {
	seen := make(map[string]bool)
	for _, row := range data.matches {
		hit := row.target.Find.Hit
		if hit.Source == "fact" {
			seen[hit.ID] = true
		}
	}
	for _, f := range data.facts {
		if !seen[f.ID] {
			item := command.Item{ID: "fact:" + f.ID, Title: clip(f.Content, 60),
				Detail: "记忆 · " + memories.CategoryName(f.Category) + " · " + m.ScopeName(scopeOf(f)) + " · " + kit.Ago(time.Unix(f.UpdatedAt, 0))}
			out = append(out, paletteRow{Item: item, icon: "Brain"})
		}
	}
	return out
}
