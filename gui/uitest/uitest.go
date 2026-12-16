// Package uitest builds isolated fixtures for the views' tests: a fresh pro-memory home with a few
// projects and facts, opened through pkg/app exactly as the app opens the real one.
package uitest

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Zker67/pro-memory/gui/model"
	"github.com/Zker67/pro-memory/pkg/app"
)

// Fixture is an isolated home, the service over it and the window's model.
type Fixture struct {
	Root  string
	Svc   *app.Service
	Model *model.Model
	// Alpha and Beta are projects under the hub Root/ws, Alpha in repo mode.
	Alpha, Beta app.ProjectRecord
}

// New makes the fixture; everything lives under t.TempDir().
func New(t *testing.T) *Fixture {
	t.Helper()
	root := t.TempDir()
	svc, err := app.Open(app.Options{
		Home:      filepath.Join(root, "home"),
		HooksHome: filepath.Join(root, "user"),
		CLIPath:   filepath.Join(root, "bin", "pro-memory.exe"),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = svc.Close() })
	ws := filepath.Join(root, "ws")
	for _, d := range []string{"alpha", "beta"} {
		if err := os.MkdirAll(filepath.Join(ws, d, ".git"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := svc.ScanProjects(app.ScanRequest{Root: ws, Depth: 1, MarkHub: true, Realm: "personal"}); err != nil {
		t.Fatal(err)
	}
	f := &Fixture{Root: root, Svc: svc}
	projects, err := svc.Projects()
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range projects {
		switch p.Name {
		case "alpha":
			f.Alpha = p.ProjectRecord
		case "beta":
			f.Beta = p.ProjectRecord
		}
	}
	must := func(_ app.Fact, err error) {
		if err != nil {
			t.Fatal(err)
		}
	}
	must(svc.AddFact(app.GlobalKey, "preference", "", "回复一律用简体中文"))
	must(svc.AddFact(f.Alpha.Key, "decision", "db", "alpha 使用 SQLite WAL 模式"))
	must(svc.AddFact(f.Alpha.Key, "fact", "ops", "staging 服务监听 10.0.0.5:8080"))
	must(svc.AddFact(f.Beta.Key, "planned", "", "beta 迁移到 Postgres 17"))
	if _, err := svc.RepoEnable(f.Alpha.Key); err != nil {
		t.Fatal(err)
	}
	f.Model = model.New(svc, filepath.Join(root, "prefs"))
	return f
}

// Settle lets work started on goroutines (kit.Async) finish and its results land: it advances the
// tester's clock in frames while giving the goroutines real time to run.
func Settle(tt interface{ Advance(time.Duration) }) {
	for range 30 {
		time.Sleep(4 * time.Millisecond)
		tt.Advance(16 * time.Millisecond)
	}
}
