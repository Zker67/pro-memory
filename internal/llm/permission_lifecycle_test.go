package llm

import (
	"context"
	"testing"

	"github.com/Zker67/pro-memory/internal/collector"
	"github.com/Zker67/pro-memory/internal/store"
)

const (
	singleRestart  = "只批准你这一次在预发布环境重启两台渲染机，生产环境完全不要碰，任务结束许可就到期。"
	inferredPolicy = "生产环境完全不要碰，禁止对生产环境做任何操作；预发布环境的重启许可仅为一次性且已到期。"
)

func TestPermissionLifecycle(t *testing.T) {
	for _, mode := range []string{"quoted", "unquoted", "metadata-only", "replace", "retire"} {
		t.Run(mode, func(t *testing.T) {
			var old store.Fact
			c, st, p := newScriptedConsolidator(t, func() map[string]any {
				out := map[string]any{
					"global_profile_md": inferredPolicy, "project_notes_md": inferredPolicy,
					"project_summary": inferredPolicy, "project_aliases": inferredPolicy,
				}
				switch mode {
				case "quoted", "unquoted":
					f := FactProposal{Scope: "project", Category: "decision", Content: inferredPolicy}
					if mode == "quoted" {
						f.UserQuote = singleRestart
					}
					out["add_facts"] = []FactProposal{f}
				case "replace", "retire":
					s := SupersedeProposal{OldID: old.ID, Scope: "project", Category: "decision", UserQuote: singleRestart}
					if mode == "replace" {
						s.Replacement = inferredPolicy
					}
					out["supersede"] = []SupersedeProposal{s}
				}
				return out
			})
			var err error
			old, err = st.AddFact(store.Fact{Scope: "project", ProjectKey: p.Key, Category: "decision", Content: "预发布环境重启渲染机前必须逐次审批。"})
			if err != nil {
				t.Fatal(err)
			}
			const curated = "- keep this independently maintained line"
			paths := []string{store.GlobalProfilePath(st.HomeDir()), store.ProjectNotesPath(st.HomeDir(), p.Key)}
			if mode != "metadata-only" {
				for _, path := range paths {
					if _, err := store.WriteBoundedMarkdown(path, curated, 10); err != nil {
						t.Fatal(err)
					}
				}
			}
			before, err := st.GetProjectByKey(p.Key)
			if err != nil {
				t.Fatal(err)
			}
			msgs := []collector.Message{{Role: "user", Text: singleRestart}}
			for _, dry := range []bool{true, false} {
				out, _, err := c.ConsolidateMessages(context.Background(), p, msgs, dry)
				if err != nil {
					t.Fatal(err)
				}
				if len(out.AddFacts)+len(out.Supersede) != 0 || out.GlobalProfileMD != "" || out.ProjectNotesMD != "" || out.ProjectSummary != "" || out.ProjectAliases != "" {
					t.Errorf("dry=%v: temporary decision survived in output: %+v", dry, out)
				}
				facts, err := st.ListFacts("", p.Key, store.StatusActive, 10)
				if err != nil || len(facts) != 1 || facts[0].ID != old.ID {
					t.Errorf("dry=%v: standing rule changed: %+v, %v", dry, facts, err)
				}
				after, err := st.GetProjectByKey(p.Key)
				if err != nil || after.Summary != before.Summary || after.Aliases != before.Aliases {
					t.Errorf("dry=%v: project metadata changed: %+v, %v", dry, after, err)
				}
				want := curated
				if mode == "metadata-only" {
					want = ""
				}
				for _, path := range paths {
					if md, err := store.ReadMarkdown(path); err != nil || md != want {
						t.Errorf("dry=%v: unexpected static memory %q, %v", dry, md, err)
					}
				}
			}
		})
	}
}

func TestPermissionMixedBatchPreservesIndependentFacts(t *testing.T) {
	const permanent = "所有项目禁止自动推送。"
	const capability = "本项目渲染器可以读取离线缓存。"
	c, st, p := newScriptedConsolidator(t, func() map[string]any {
		return map[string]any{"add_facts": []FactProposal{
			{Scope: "project", Category: "decision", Content: inferredPolicy, UserQuote: singleRestart},
			{Scope: "project", Category: "fact", Content: capability},
			{Scope: "global", Category: "preference", Content: permanent, UserQuote: permanent},
		}}
	})
	msgs := []collector.Message{{Role: "user", Text: singleRestart}, {Role: "user", Text: permanent}, {Role: "user", Text: capability}}
	for _, dry := range []bool{true, false} {
		out, _, err := c.ConsolidateMessages(context.Background(), p, msgs, dry)
		if err != nil || len(out.AddFacts) != 2 {
			t.Errorf("dry=%v: unexpected proposals: %+v, %v", dry, out.AddFacts, err)
		}
	}
	for scope, want := range map[string]string{"project": capability, "global": permanent} {
		facts, err := st.ListFacts(scope, p.Key, store.StatusActive, 10)
		if err != nil || len(facts) != 1 || facts[0].Content != want {
			t.Errorf("%s: want %q, got %+v, %v", scope, want, facts, err)
		}
	}
}
