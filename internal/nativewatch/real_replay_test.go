package nativewatch

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/native"
	"github.com/Zker67/pro-memory/internal/store"
)

// Only booleans cross the boundary between read-only sampling and replay.
// The optional second envelope is the client's echo of the same visible turn.
type replayShape struct {
	assistant, event, echo bool
}

func sampleCodexShapes() []replayShape {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil
	}
	dir := filepath.Join(home, ".codex", "sessions")
	for _, p := range []string{filepath.Dir(dir), dir} {
		info, err := os.Lstat(p)
		if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return nil
		}
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil
	}
	defer root.Close()
	const maxBytes = 2 << 20
	var shapes []replayShape
	remaining := 12
	_ = fs.WalkDir(root.FS(), ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !d.Type().IsRegular() || !strings.HasPrefix(d.Name(), "rollout-") || !strings.HasSuffix(d.Name(), ".jsonl") {
			return nil
		}
		info, err := d.Info()
		if err != nil || !info.Mode().IsRegular() || info.Size() > maxBytes {
			return nil
		}
		f, err := root.Open(path)
		if err != nil {
			return nil
		}
		defer f.Close()
		remaining--
		shapes = visibleShapes(io.LimitReader(f, maxBytes))
		if len(shapes) >= 4 || remaining == 0 {
			return fs.SkipAll
		}
		return nil
	})
	return shapes
}

// Decode only fields needed to recognize the two Codex envelopes. Compare
// adjacent text in memory, without emitting text, derived IDs, or source paths.
func visibleShapes(src io.Reader) []replayShape {
	var out []replayShape
	var prev string
	lines := bufio.NewScanner(src)
	lines.Buffer(nil, 2<<20)
	for lines.Scan() && len(out) < 12 {
		var row struct {
			Type    string
			Payload struct {
				Type, Role, Message string
				Content             []struct{ Type, Text string }
			}
		}
		if json.Unmarshal(lines.Bytes(), &row) != nil {
			continue
		}
		p := row.Payload
		var shape replayShape
		var text string
		switch {
		case row.Type == "event_msg" && (p.Type == "user_message" || p.Type == "agent_message"):
			shape.event = true
			shape.assistant = p.Type == "agent_message"
			text = p.Message
		case row.Type == "response_item" && p.Type == "message" && (p.Role == "user" || p.Role == "assistant"):
			shape.assistant = p.Role == "assistant"
			for _, block := range p.Content {
				if block.Type == "input_text" || block.Type == "output_text" {
					text += block.Text
				}
			}
		default:
			continue
		}
		text = strings.TrimSpace(text)
		if text == "" {
			continue
		}
		if text == prev && len(out) > 0 {
			last := &out[len(out)-1]
			if !last.echo && shape.event != last.event && shape.assistant == last.assistant {
				last.echo = true
				prev = ""
				continue
			}
		}
		out = append(out, shape)
		prev = text
	}
	return out
}

func (s replayShape) role() string {
	if s.assistant {
		return "assistant"
	}
	return "user"
}

func (s replayShape) encode(i int) string {
	block, kind := "input_text", "user_message"
	if s.assistant {
		block, kind = "output_text", "agent_message"
	}
	stamp := time.Now().Add(time.Duration(i-60) * time.Second).UTC().Format(time.RFC3339)
	event := fmt.Sprintf(`{"timestamp":%q,"type":"event_msg","payload":{"type":%q,"message":"synthetic turn %d"}}`+"\n", stamp, kind, i)
	message := fmt.Sprintf(`{"timestamp":%q,"type":"response_item","payload":{"type":"message","role":%q,"content":[{"type":%q,"text":"synthetic turn %d"}]}}`+"\n", stamp, s.role(), block, i)
	if s.event {
		message, event = event, message
	}
	if s.echo {
		return message + event
	}
	return message
}

// Run explicitly with PRO_MEMORY_TEST_CODEX_REPLAY=1. No models or client
// processes are involved. The watcher only sees synthetic temporary files.
func TestOptInCodexReplay(t *testing.T) {
	if os.Getenv("PRO_MEMORY_TEST_CODEX_REPLAY") != "1" {
		t.Skip("local format sampling requires explicit opt-in")
	}
	shapes := sampleCodexShapes()
	if len(shapes) < 4 {
		t.Fatal("insufficient local message envelopes for replay")
	}
	home, root, cwd := t.TempDir(), t.TempDir(), t.TempDir()
	cfg := config.Default()
	cfg.Sync.AutoTrigger = false
	cfg.LLM.Provider = "none"
	cfg.Collector.Roots["codex"], cfg.Collector.History = root, true
	if config.Save(home, cfg) != nil {
		t.Fatal("isolated setup failed")
	}
	st, err := store.Open(home, config.StateDBPath(home))
	if err != nil {
		t.Fatal("isolated store failed")
	}
	defer st.Close()
	path := filepath.Join(root, "rollout-synthetic.jsonl")
	appendRows := func(data string) {
		t.Helper()
		f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
		if err != nil {
			t.Fatal("isolated replay open failed")
		}
		_, err = f.WriteString(data)
		if f.Close() != nil || err != nil {
			t.Fatal("isolated replay write failed")
		}
	}
	type observation struct {
		full, failed bool
		added        int
	}
	observe := func() (func(), <-chan observation) {
		ctx, cancel := context.WithCancel(context.Background())
		results := make(chan observation, 16)
		done := make(chan struct{})
		go func() {
			defer close(done)
			run(ctx, native.WatchRoots(cfg), func(ctx context.Context, paths []string) error {
				report, err := native.Scan(ctx, st, cfg, paths)
				select {
				case results <- observation{paths == nil, err != nil || report.Errors != 0, report.Added}:
				case <-ctx.Done():
				}
				return err
			}, schedule{100 * time.Millisecond, 2 * time.Second, 100 * time.Millisecond})
		}()
		return func() { cancel(); <-done }, results
	}
	check := func(ch <-chan observation, full bool, total, added int) {
		t.Helper()
		deadline := time.After(7 * time.Second)
		for {
			select {
			case got := <-ch:
				if got.failed {
					t.Fatal("replay scan failed")
				}
				if got.full != full && got.added == 0 {
					continue
				}
				if got.full != full || got.added != added {
					t.Fatalf("unexpected scan at turn %d: full=%t added=%d", total, got.full, got.added)
				}
				rows, err := st.NativeBatch(cfg.Collector.Roots, len(shapes)+1, 0)
				if err != nil || len(rows) != total {
					t.Fatalf("expected %d turns, got %d", total, len(rows))
				}
				for i, row := range rows {
					if row.Body != fmt.Sprintf("synthetic turn %d", i) || row.Role != shapes[i].role() || row.Session != "synthetic" {
						t.Fatalf("turn mismatch at position %d", i)
					}
				}
				return
			case <-deadline:
				t.Fatalf("replay timed out at turn %d", total)
			}
		}
	}
	header := fmt.Sprintf(`{"type":"session_meta","payload":{"id":"synthetic","cwd":%q}}`+"\n", filepath.ToSlash(cwd))
	appendRows(header + shapes[0].encode(0))
	stop, events := observe()
	defer stop()
	check(events, true, 1, 1)
	second := shapes[1].encode(1)
	cut := strings.IndexByte(second, '\n') / 2
	appendRows(second[:cut])
	check(events, false, 1, 0)
	appendRows(second[cut:])
	check(events, false, 2, 1)
	for range 8 {
		appendRows("\n")
	}
	check(events, false, 2, 0)
	stop()
	for i := 2; i < len(shapes); i++ {
		appendRows(shapes[i].encode(i))
	}
	stopAgain, events := observe()
	defer stopAgain()
	check(events, true, len(shapes), len(shapes)-2)
	check(events, true, len(shapes), 0)
	t.Logf("Codex replay verified %d synthetic turns across live writes, restart and reconciliation", len(shapes))
}
