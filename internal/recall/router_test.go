package recall_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/hook"
	"github.com/Zker67/pro-memory/internal/project"
	"github.com/Zker67/pro-memory/internal/recall"
	"github.com/Zker67/pro-memory/internal/store"
	"github.com/Zker67/pro-memory/internal/testutil"
)

func TestCrossProjectLocalAliasAndReferenceHint(t *testing.T) {
	home := t.TempDir()
	st, err := store.Open(home, filepath.Join(home, "state.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer st.Close()

	projA := project.Resolve(testutil.ProjectDir(t, filepath.Join(t.TempDir(), "app-a")))
	projB := project.Resolve(testutil.ProjectDir(t, filepath.Join(t.TempDir(), "cuepad")))
	refC := project.Resolve(testutil.ProjectDir(t, filepath.Join(t.TempDir(), "upstream-openhands")))

	_, _ = st.UpsertProjectRecord(store.ProjectRecord{Key: projA.Key, Name: projA.Name, Root: projA.Root, Role: project.RoleProject})
	_, _ = st.UpsertProjectRecord(store.ProjectRecord{Key: projB.Key, Name: projB.Name, Root: projB.Root, Role: project.RoleProject, Aliases: "桌面快捷面板", Summary: "Windows app launcher"})
	_, _ = st.UpsertProjectRecord(store.ProjectRecord{Key: refC.Key, Name: refC.Name, Root: refC.Root, Role: project.RoleReference, Aliases: "OpenHands", Summary: "Upstream reference agent framework"})

	_, _ = st.AddFact(store.Fact{Scope: store.ScopeProject, ProjectKey: projB.Key, Category: "decision", Content: "CuePad uses MyGo frameless window and native system tray", Tags: "tray,mygo,window"})

	cfg := config.Default()
	cfg.Recall.Mode = "local"
	cfg.Recall.CrossProject = true
	eng := recall.NewEngine(home, cfg, st)

	// 1) Mentioning alias of project B from project A recalls B's card.
	res, err := eng.Recall(context.Background(), projA.Key, "参考一下桌面快捷面板的 tray 和 mygo 实现", 3, nil, "", "")
	if err != nil {
		t.Fatalf("Recall cross-project local: %v", err)
	}
	if res.RouteSource != "local" || len(res.Facts) == 0 || res.Facts[0].ProjectKey != projB.Key {
		t.Fatalf("expected routed local fact from projB, got %+v", res)
	}

	// 2) Normal prompt in project A without mentioning B must NOT leak B's facts.
	resPlain, err := eng.Recall(context.Background(), projA.Key, "修复当前项目的 tray icon 闪烁问题", 3, nil, "", "")
	if err != nil {
		t.Fatalf("Recall plain: %v", err)
	}
	if len(resPlain.Facts) != 0 || len(resPlain.RoutedProjects) != 0 {
		t.Fatalf("expected strict isolation when other project not mentioned, got %+v", resPlain)
	}

	// 3) Mentioning a never-chatted read-only reference repo returns a ReferenceHint with path and summary.
	resRef, err := eng.Recall(context.Background(), projA.Key, "参考一下 OpenHands 里的沙箱架构", 3, nil, "", "")
	if err != nil {
		t.Fatalf("Recall reference: %v", err)
	}
	if len(resRef.ReferenceHints) != 1 || resRef.ReferenceHints[0].Key != refC.Key || resRef.ReferenceHints[0].Role != project.RoleReference {
		t.Fatalf("expected reference hint for OpenHands, got %+v", resRef)
	}
}

func TestHubDirectoryJevSemanticRoutingAndHookTagging(t *testing.T) {
	home := t.TempDir()
	st, err := store.Open(home, filepath.Join(home, "state.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer st.Close()

	hubDir := testutil.TempProject(t)
	hubID := project.Resolve(hubDir)
	chatDir := testutil.ProjectDir(t, filepath.Join(hubDir, "4-qa-agent"))
	chatID := project.Resolve(chatDir)
	otherDir := testutil.ProjectDir(t, filepath.Join(hubDir, "20037-steam-showcase"))
	otherID := project.Resolve(otherDir)

	_, _ = st.UpsertProjectRecord(store.ProjectRecord{Key: hubID.Key, Name: hubID.Name, Root: hubID.Root, Role: project.RoleHub, Summary: "Company workspace hub"})
	_, _ = st.UpsertProjectRecord(store.ProjectRecord{Key: chatID.Key, Name: chatID.Name, Root: chatID.Root, Role: project.RoleProject, ParentKey: hubID.Key, Summary: "Internal team chat platform"})
	_, _ = st.UpsertProjectRecord(store.ProjectRecord{Key: otherID.Key, Name: otherID.Name, Root: otherID.Root, Role: project.RoleProject, ParentKey: hubID.Key, Summary: "Steam game showcase site"})

	_, _ = st.AddFact(store.Fact{Scope: store.ScopeProject, ProjectKey: chatID.Key, Category: "decision", Content: "Chat platform backend runs on port 20041 with PostgreSQL", Tags: "port,deploy"})
	_, _ = st.AddFact(store.Fact{Scope: store.ScopeProject, ProjectKey: otherID.Key, Category: "decision", Content: "Steam showcase uses static export", Tags: "build"})

	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		questions, _ := body["questions"].(map[string]any)
		stateMap, _ := body["state"].(map[string]any)
		w.Header().Set("Content-Type", "application/json")

		if _, isRoute := questions["needs_project"]; isRoute {
			answers := map[string]any{
				"needs_project": map[string]any{"type": "noul", "noul": 0.92},
			}
			if projs, ok := stateMap["projects"].(map[string]any); ok {
				for shortID, raw := range projs {
					pm, _ := raw.(map[string]any)
					name, _ := pm["name"].(string)
					score := 0.04
					if name == "4-qa-agent" {
						score = 0.89
					}
					answers["fit::"+shortID] = map[string]any{"type": "noul", "noul": score}
				}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"model":   "jev-latest",
				"answers": answers,
			})
			return
		}

		// Second call: card recall via parallel fit::Mxx Noul
		answers := map[string]any{
			"needs_memory": map[string]any{"type": "noul", "noul": 0.95},
		}
		if cands, ok := stateMap["candidates"].(map[string]any); ok {
			for shortID, raw := range cands {
				cm, _ := raw.(map[string]any)
				content, _ := cm["content"].(string)
				score := 0.06
				if strings.Contains(content, "20041") {
					score = 0.93
				}
				answers["fit::"+shortID] = map[string]any{"type": "noul", "noul": score}
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"model":   "jev-latest",
			"answers": answers,
		})
	}))
	defer srv.Close()

	cfg := config.Default()
	cfg.Recall.Mode = "decision"
	cfg.Recall.BaseURL = srv.URL
	cfg.Recall.TimeoutMS = 1000
	cfg.Recall.CrossProject = true
	cfg.Recall.HubRouteAll = true
	cfg.Sync.AutoTrigger = false
	_ = config.SaveRecallAPIKey(home, "test-jev-key")

	// Prompt from Hub dir using semantic Chinese description without exact folder name "4-qa-agent".
	payload := map[string]any{
		"cwd":        hubDir,
		"session_id": "sess-hub-1",
		"prompt":     "内部聊天平台后端部署在哪个端口？",
	}
	rawIn, _ := json.Marshal(payload)
	out, err := hook.Execute(home, cfg, hook.HostClaude, hook.EventPrompt, hubDir, bytes.NewReader(rawIn))
	if err != nil {
		t.Fatalf("hook.Execute: %v", err)
	}
	outStr := string(out)
	if !strings.Contains(outStr, "(ref:4-qa-agent/decision)") || !strings.Contains(outStr, "port 20041") {
		t.Fatalf("expected cross-project ref tag and chat fact in hook output, got: %s", outStr)
	}
	if !strings.Contains(outStr, "OTHER registered projects") {
		t.Fatalf("expected cross-project anti-contamination header, got: %s", outStr)
	}
	if atomic.LoadInt32(&calls) != 2 {
		t.Fatalf("expected 2 Jev calls (route + card recall), got %d", calls)
	}
}
