package historysource_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zker67/pro-memory/internal/historysource"
	"github.com/Zker67/pro-memory/internal/native/testdata/clients"
	"github.com/Zker67/pro-memory/internal/store"
)

// A display value can be edited or round-tripped by a client. Neither the
// display's project nor a serialized action may impersonate a checked origin.
func TestActionsPreservePrivateOrigin(t *testing.T) {
	base := t.TempDir()
	ctx := t.Context()
	db := filepath.Join(base, "state.db")
	writer, err := store.Open(base, db)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	root := filepath.Join(base, "account")
	project := filepath.Join(base, "private-workspace")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	const name = "thread.jsonl"
	path := filepath.Join(root, name)
	if err := os.WriteFile(path, []byte("private-message"), 0600); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	roots := map[string]string{"codex": root}
	file := store.NativeFile{Key: "thread", RelativePath: name, Stamp: historysource.FileStamp(info) + "|private-generation"}
	msg := store.NativeMessage{Host: "codex", Root: root, Session: "thread", UID: "first", TS: 42, Role: "user", Status: "history", CWD: project, Body: "private-message"}
	if _, _, err := writer.CommitNative(ctx, file, []store.NativeMessage{msg}); err != nil {
		t.Fatal(err)
	}
	reader, err := store.OpenReadOnly(base, db)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	page, err := reader.History(ctx, roots, store.HistoryFilter{Project: project})
	if err != nil || len(page.Threads) != 1 {
		t.Fatal("missing isolated session", err)
	}
	thread := page.Threads[0]
	thread.Project = base
	a, err := historysource.Actions(ctx, reader, roots, thread)
	if err != nil || a.SourcePath != path || a.ResumeCommand != "codex resume thread" {
		t.Fatal("missing verified source", err)
	}
	a.SourcePath = "edited"
	if r, p := historysource.CheckedOrigin(a); r != root || p != project {
		t.Fatal("unchecked display fields redirected origin")
	}
	raw, err := json.Marshal(a)
	if err != nil || strings.Contains(string(raw), "private-") {
		t.Fatal("private origin escaped serialization", err)
	}
	var display historysource.HistoryActions
	if err := json.Unmarshal(raw, &display); err != nil {
		t.Fatal(err)
	}
	if r, p := historysource.CheckedOrigin(display); r != "" || p != "" || display == a {
		t.Fatal("serialized display preserved the trusted binding")
	}
	delete(roots, "codex")
	if revoked, err := historysource.Actions(ctx, reader, roots, thread); !errors.Is(err, store.ErrHistoryUnavailable) || revoked != (historysource.HistoryActions{}) {
		t.Fatal("revoked source returned actions", err)
	}
}

func TestAlmaSourceLinksRequireVerifiedDefaultDatabase(t *testing.T) {
	const sid = "preview-100"
	for _, tc := range []struct {
		name, rel, reason string
		custom, db        bool
	}{
		{"default database", "chat_threads.db", "", false, true},
		{"alternate database", "chat_threads.db", "其他 Alma 账号", true, true},
		{"renamed export", "chat_threads.db", "无法确认 Alma 原始数据库", false, false},
		{"backup JSON", "exports/backup.json", "备份", false, false},
		{"backup ZIP", "backup.zip", "备份", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base := t.TempDir()
			for _, name := range []string{"HOME", "USERPROFILE", "APPDATA", "XDG_CONFIG_HOME"} {
				t.Setenv(name, base)
			}
			root := historysource.SuggestedRoots("alma")[0]
			if tc.custom {
				root = filepath.Join(base, "different")
			}
			rel := filepath.FromSlash(tc.rel)
			file := filepath.Join(root, rel)
			if tc.db {
				if err := os.MkdirAll(filepath.Dir(root), 0700); err != nil {
					t.Fatal(err)
				}
				if err := clients.Write(root, "alma", base, "question", "answer", 100); err != nil {
					t.Fatal(err)
				}
			} else {
				if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(file, []byte("export"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			info, err := os.Stat(file)
			if err != nil {
				t.Fatal(err)
			}
			home := t.TempDir()
			st, err := store.Open(home, filepath.Join(home, "state.db"))
			if err != nil {
				t.Fatal(err)
			}
			defer st.Close()
			roots := map[string]string{"alma": root}
			f := store.NativeFile{Key: "alma", RelativePath: rel, Stamp: historysource.FileStamp(info)}
			m := store.NativeMessage{Host: "alma", Root: root, Session: sid, UID: "q", TS: 100, Role: "user", Status: "history", Body: "question", CWD: base}
			if _, _, err := st.CommitNative(t.Context(), f, []store.NativeMessage{m}); err != nil {
				t.Fatal(err)
			}
			page, err := st.History(t.Context(), roots, store.HistoryFilter{Host: "alma"})
			if err != nil || len(page.Threads) != 1 {
				t.Fatal("missing session", err)
			}
			a, err := historysource.Actions(t.Context(), st, roots, page.Threads[0])
			if err != nil {
				t.Fatal(err)
			}
			if tc.reason == "" {
				if a.ResumeLink != "alma://thread/"+sid || historysource.BackupLink(a) != "" {
					t.Fatal("verified database lost its link", a)
				}
				return
			}
			raw, err := json.Marshal(a)
			if err != nil || strings.Contains(string(raw), "alma://") || a.ResumeLink != "" || a.ResumeCommand != "" || !strings.Contains(a.SourceStatus, tc.reason) {
				t.Fatal("unsafe action", a, err)
			}
			if (historysource.BackupLink(a) != "") != (tc.reason == "备份") {
				t.Fatal("manual backup link should only be available for an export")
			}
		})
	}
}
