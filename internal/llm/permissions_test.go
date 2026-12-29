package llm

import (
	"strings"
	"testing"

	"github.com/Zker67/pro-memory/internal/collector"
	"github.com/Zker67/pro-memory/internal/store"
)

func TestTemporaryPermissionEvidence(t *testing.T) {
	c, _, proj := newScriptedConsolidator(t, func() map[string]any { return nil })
	const budget = "允许两种翻译引擎合计最多 18 次请求，累计输入不超过 6 万字符。"
	const english = "You may restart staging just once. Do not touch production. Permission expires when the task ends."
	for _, tc := range []struct{ name, user, quote, content string }{
		{"detached limit", singleRestart, "", "禁止操作生产环境。"},
		{"partial quote", singleRestart, "生产环境完全不要碰", "生产环境只读。"},
		{"detached grant", singleRestart, "", "以后可随时重启渲染机。"},
		{"scope lost", singleRestart, "", "可以重启预发布环境。"},
		{"split lines", "仅本次允许重启预发。\n生产环境不要碰。", "生产环境不要碰。", "生产环境禁止手动部署。"},
		{"long input", strings.Repeat("上下文", 120) + singleRestart, "", "生产环境禁止任何操作。"},
		{"no comma", "这次允许你重启预发但不要操作生产环境。", "", "生产环境严禁操作。"},
		{"restricted operation", "这次只能在预发布重启，生产环境不要碰。", "", "生产环境禁止任何操作。"},
		{"restricted without grant verb", "本次仅可删除临时文件。", "", "可以删除临时文件。"},
		{"expiry only", "", "", "本次重启授权已失效。"},
		{"budget", budget, budget, "调用翻译引擎的额度为 18 次。"},
		{"budget limit", budget, "", "累计输入不得超过 6 万字符。"},
		{"once", "允许 1 次，检查返回的语言代码。", "允许 1 次，检查返回的语言代码。", "允许查询语言代码。"},
		{"english", english, "", "Production is off limits."},
		{"english grant", english, "", "The agent may restart staging at any time."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := newScopeGuard(c, proj, []collector.Message{{Role: "user", Text: tc.user}}, routingPlan{})
			for _, cat := range []string{"preference", "decision", "pitfall", "workflow", "planned", "fact"} {
				for _, scope := range []string{"global", "project"} {
					p := FactProposal{Category: cat, Scope: scope, UserQuote: tc.quote, Content: tc.content}
					if g.classify(&p) {
						t.Fatalf("persisted %s/%s: %q", scope, cat, p.Content)
					}
				}
			}
		})
	}
}

func TestPermissionPreserveIndependentEvidence(t *testing.T) {
	c, _, proj := newScriptedConsolidator(t, func() map[string]any { return nil })
	for _, tc := range []struct{ scope, category, text string }{
		{"global", "preference", "所有项目禁止自动推送，只有我明确说可以推送时才执行。"},
		{"global", "workflow", "所有仓库未经明确授权，不得直接删除数据。"},
		{"global", "workflow", "所有项目推送前都要获得我的明确同意。"},
		{"project", "decision", "本项目生产环境长期禁止人工部署。"},
		{"project", "workflow", "重启渲染机必须先获批准。"},
		{"project", "fact", "本项目 API 允许客户端读取公开日志。"},
		{"project", "decision", "CI 自动部署测试站点。"},
		{"project", "decision", "普通成员允许上传附件，管理员允许删除附件。"},
		{"project", "fact", "OAuth 临时授权码在 10 分钟后过期。"},
		{"project", "decision", "生产环境渲染机使用 Linux。"},
		{"project", "workflow", "All deployments require approval. Never push without approval."},
	} {
		t.Run(tc.text, func(t *testing.T) {
			for _, text := range []string{tc.text, singleRestart + "\n" + tc.text, "这次允许你重启预发。\n" + tc.text} {
				g := newScopeGuard(c, proj, []collector.Message{{Role: "user", Text: text}}, routingPlan{})
				p := FactProposal{Scope: tc.scope, Category: tc.category, Content: tc.text, UserQuote: tc.text}
				if !g.classify(&p) || p.Scope != tc.scope || p.Content != tc.text {
					t.Fatalf("dropped or changed independent %q in %q: %+v", tc.text, text, p)
				}
			}
		})
	}
}

func TestTemporaryPermissionSideChannels(t *testing.T) {
	c, _, proj := newScriptedConsolidator(t, func() map[string]any { return nil })
	const limit = "生产环境禁止手动操作。"
	const unrelated = "图形后端使用 Vulkan。"
	old := store.Fact{ID: "old", Scope: "project", ProjectKey: proj.Key, Content: "渲染机重启必须先获批准。"}
	technical := store.Fact{ID: "technical", Scope: "project", ProjectKey: proj.Key, Category: "decision", Content: "渲染机图形后端使用 OpenGL。"}
	g := newScopeGuard(c, proj, []collector.Message{{Role: "user", Text: singleRestart}, {Role: "user", Text: unrelated}}, routingPlan{}, []store.Fact{old, technical})
	out := ConsolidationOutput{
		ProjectNotesMD: limit, ProjectSummary: unrelated, ProjectAliases: limit,
		RoutedProjectNotesMD: map[string]string{"a": limit, "b": unrelated},
		AddFacts:             []FactProposal{{Scope: "project", Content: unrelated, Tags: limit}},
	}
	g.filter(&out, &ApplySummary{}, "")
	if out.ProjectSummary != unrelated || out.ProjectNotesMD != "" || out.ProjectAliases != "" || len(out.RoutedProjectNotesMD) != 1 || out.RoutedProjectNotesMD["b"] != unrelated || len(out.AddFacts) != 1 || out.AddFacts[0].Tags != "" {
		t.Fatalf("unrelated fields must survive: %+v", out)
	}
	out = ConsolidationOutput{Supersede: []SupersedeProposal{{OldID: old.ID}, {OldID: technical.ID, UserQuote: unrelated, Replacement: unrelated, Scope: "project", Category: "decision"}}}
	g.filter(&out, &ApplySummary{}, "")
	if len(out.Supersede) != 1 || out.Supersede[0].OldID != technical.ID || out.Supersede[0].Replacement != unrelated {
		t.Fatalf("expected only the technical update, got %+v", out.Supersede)
	}
}

func TestPermissionExplicitWithdrawal(t *testing.T) {
	c, _, proj := newScriptedConsolidator(t, func() map[string]any { return nil })
	const q = "你记错了，之前批准重启渲染机只限这一次，不是全局授权，撤销原规则。"
	old := store.Fact{ID: "old", Scope: "global", Content: "默认允许重启渲染机。"}
	for _, role := range []string{"user", "assistant"} {
		g := newScopeGuard(c, proj, []collector.Message{{Role: role, Text: q}}, routingPlan{}, []store.Fact{old})
		out := ConsolidationOutput{Supersede: []SupersedeProposal{{OldID: old.ID, UserQuote: q, Replacement: "可临时重启渲染机。"}}}
		g.filter(&out, &ApplySummary{}, "")
		if role == "user" && (len(out.Supersede) != 1 || out.Supersede[0].Replacement != "") || role == "assistant" && len(out.Supersede) != 0 {
			t.Fatalf("%s: %+v", role, out)
		}
	}
}
