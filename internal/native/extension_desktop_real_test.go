package native

import (
	"bufio"
	"encoding/base32"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/store"
)

// Read only known transcript paths on explicit opt-in. Keep the history DB
// in memory, use a temporary grant, and never log titles, names or bodies.
func TestRealDesktopHistory(t *testing.T) {
	if os.Getenv("PRO_MEMORY_TEST_REAL_DESKTOP") != "1" {
		t.Skip("local transcript audit disabled")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal("home directory unavailable")
	}
	app, err := os.UserConfigDir()
	if err != nil {
		t.Fatal("application data directory unavailable")
	}
	for host, root := range map[string]string{
		"craft":    filepath.Join(home, ".craft-agent", "workspaces"),
		"grok_bot": filepath.Join(app, "Grok Bot", "sand-client-persistence"),
	} {
		t.Run(host, func(t *testing.T) {
			if !realPath(root) {
				t.Skip("no local transcript directory")
			}
			var stats auditExtraStats
			visible := 0
			err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
				if err != nil {
					return err
				}
				if !d.Type().IsRegular() || !matchExtension(host, path) || !realPath(path) {
					return nil
				}
				info, err := d.Info()
				if err != nil {
					return err
				}
				want, err := desktopExpected(host, path)
				if err != nil {
					return err
				}
				if len(want) > 0 {
					visible++
				}
				stats.check(want, func(emit func(Record) error) error {
					_, e := parseExtension(t.Context(), host, path, root, Cursor{}, info.Size(), emit)
					return e
				})
				return nil
			})
			if err != nil {
				t.Fatal("unable to verify source format")
			}
			stats.result(t)
			checkDesktopHistory(t, host, root, visible, stats.Users+stats.Answers)
		})
	}
	t.Run("doubao", func(t *testing.T) {
		// A profile's normal chat cache and cloud tasks aren't local trajectories.
		checked := 0
		for _, base := range []string{filepath.Join(home, "AppData", "Local", "Doubao"), filepath.Join(home, "AppData", "Local", "Doubao", "User Data"), filepath.Join(app, "Doubao"), filepath.Join(home, "AppData", "Local", "DoubaoWork")} {
			if !realPath(base) {
				continue
			}
			profiles, err := os.ReadDir(base)
			if err != nil {
				t.Fatal("profile directory unavailable")
			}
			for _, profile := range profiles {
				if !profile.IsDir() {
					continue
				}
				root := filepath.Join(base, profile.Name(), ".doubao", "agent_mode", "workspace", ".sessions")
				if !realPath(root) {
					continue
				}
				checked++
				checkDesktopHistory(t, "doubao", root, -1, -1)
			}
		}
		if checked == 0 {
			t.Skip("no local .sessions task store found")
		}
	})
}

func checkDesktopHistory(t *testing.T, host, root string, threads, turns int) {
	t.Helper()
	tmp := t.TempDir()
	cfg := config.Default()
	cfg.Service.Enabled = true
	cfg.Collector.Mode = "native"
	cfg.Collector.History = false
	cfg.Collector.Roots = map[string]string{host: root}
	if err := config.Save(tmp, cfg); err != nil {
		t.Fatal("isolated grant failed")
	}
	cfg, err := config.Load(tmp)
	if err != nil {
		t.Fatal("isolated config unavailable")
	}
	st, err := store.Open(tmp, ":memory:")
	if err != nil {
		t.Fatal("isolated database unavailable")
	}
	defer st.Close()
	first, err := ScanSource(t.Context(), st, cfg, host)
	if err != nil || first.Errors != 0 {
		t.Fatalf("source scan failed, %d failures", first.Errors)
	}
	again, err := ScanSource(t.Context(), st, cfg, host)
	if err != nil || again.Errors != 0 || again.Added != 0 || again.Changed != 0 {
		t.Fatalf("unexpected rescan %+v", again)
	}
	grants := cfg.Collector.ActiveRoots()
	filter := store.HistoryFilter{Host: host, Limit: 100}
	total, read := 0, 0
	for {
		page, err := st.History(t.Context(), grants, filter)
		if err != nil || len(page.Threads) == 0 && read < page.Total {
			t.Fatal("history query incomplete")
		}
		for _, thread := range page.Threads {
			transcript, err := st.Transcript(t.Context(), grants, thread, "", 0, 0, 20)
			if err != nil || transcript.Total != thread.Count || len(transcript.Messages) == 0 {
				t.Fatal("failed to read transcript")
			}
			total += transcript.Total
			read++
		}
		if read >= page.Total {
			break
		}
		filter.Offset = read
	}
	t.Logf("candidate files=%d, visible sessions=%d, visible turns=%d, rescan added=%d", first.Files, read, total, again.Added)
	if total != first.Added || threads >= 0 && (threads != read || turns != total) {
		t.Fatalf("history and source differ: expected %d sessions, %d turns, stored %d", threads, turns, first.Added)
	}
}

// Decode the two desktop formats independently of the production adapters,
// then compare visible text digests, role order and IDs via auditExtraStats.
func desktopExpected(host, path string) ([]auditExtraTurn, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var rows []map[string]any
	switch host {
	case "craft":
		dec := json.NewDecoder(f)
		var header struct{ Hidden, TaskDraft bool }
		if err := dec.Decode(&header); err != nil {
			return nil, err
		}
		if header.Hidden || header.TaskDraft {
			return nil, nil
		}
		for {
			var row map[string]any
			if err := dec.Decode(&row); errors.Is(err, io.EOF) {
				break
			} else if err != nil {
				return nil, err
			}
			rows = append(rows, row)
		}
	case "grok_bot":
		r := bufio.NewReader(f)
		var k string
		if filepath.Ext(path) == ".kblob" {
			line, err := r.ReadBytes('\n')
			if err != nil || json.Unmarshal(line, &k) != nil {
				return nil, errExportFormat
			}
		} else {
			data, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(strings.ToUpper(strings.TrimSuffix(filepath.Base(path), ".blob")))
			if err != nil {
				return nil, err
			}
			k = string(data)
		}
		if !strings.Contains(k, ".transcript.replicas.") {
			return nil, nil
		}
		var doc struct {
			Value struct{ Entries []map[string]any }
		}
		if err := json.NewDecoder(r).Decode(&doc); err != nil {
			return nil, err
		}
		rows = doc.Value.Entries
	}
	var out []auditExtraTurn
	for _, row := range rows {
		if row["hidden"] == true {
			continue
		}
		role, _ := row["type"].(string)
		text := row["content"]
		if host == "craft" {
			if row["isStreaming"] == true || row["parentToolUseId"] != nil && row["parentToolUseId"] != "" {
				continue
			}
			if role == "plan" {
				role = "assistant"
			}
		} else {
			if row["fromAgent"] != nil || row["toAgent"] != nil || row["fromUser"] != nil {
				continue
			}
			switch row["kind"] {
			case "message":
				role, _ = row["role"].(string)
			case "send-message":
				msg, _ := row["message"].(map[string]any)
				if msg["type"] != "text" {
					continue
				}
				role, text = "assistant", msg["content"]
			default:
				continue
			}
		}
		if role != "user" && role != "assistant" {
			continue
		}
		if turn, visible := auditExtraText(role, text, host); visible {
			out = append(out, turn)
		}
	}
	return out, nil
}
