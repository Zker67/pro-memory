package native

import (
	"bufio"
	"compress/gzip"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/klauspost/compress/zstd"
)

// Explicit opt-in. Compare each visible body by digest against a separate
// decoder and never log private paths, message contents, or client errors.
func TestRealLineSources(t *testing.T) {
	if os.Getenv("PRO_MEMORY_TEST_REAL_LINES") != "1" {
		t.Skip("read-only local audit disabled")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal("missing home directory")
	}
	for host, dir := range map[string]string{"pi": ".pi/agent/sessions", "deepseek_harness": ".dsh/sessions", "omp": ".omp/agent/sessions"} {
		t.Run(host, func(t *testing.T) {
			root := filepath.Join(home, dir)
			if !realPath(root) {
				t.Skip("no local source directory")
			}
			var stats auditExtraStats
			err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
				if err != nil {
					return err
				}
				if d.IsDir() || !d.Type().IsRegular() || !matchLineSource(host, path) || !realPath(path) {
					return nil
				}
				if host == "deepseek_harness" {
					if use, err := currentHarnessLog(path); err != nil || !use {
						return err
					}
				}
				before, err := d.Info()
				if err != nil {
					return err
				}
				want, err := auditVisibleLines(host, path)
				if err != nil {
					return err
				}
				stats.check(want, func(emit func(Record) error) error {
					_, err := parseLineSource(t.Context(), host, path, root, Cursor{}, before.Size(), emit)
					return err
				})
				after, err := os.Stat(path)
				if err != nil || before.Size() != after.Size() || !before.ModTime().Equal(after.ModTime()) {
					return errors.New("file changed during audit")
				}
				return nil
			})
			if err != nil {
				t.Fatal("read-only source unavailable or changed during audit")
			}
			stats.result(t)
		})
	}
}

func auditVisibleLines(host, path string) ([]auditExtraTurn, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var src io.Reader = f
	if strings.HasSuffix(path, ".gz") {
		gz, err := gzip.NewReader(src)
		if err != nil {
			return nil, err
		}
		defer gz.Close()
		src = gz
	} else if strings.HasSuffix(path, ".zstd") {
		z, err := zstd.NewReader(src, zstd.WithDecoderConcurrency(1), zstd.WithDecoderMaxMemory(128<<20))
		if err != nil {
			return nil, err
		}
		defer z.Close()
		src = z
	}
	var turns []auditExtraTurn
	reader := bufio.NewReader(src)
	for {
		line, err := reader.ReadBytes('\n')
		if err == io.EOF {
			return turns, nil
		}
		if err != nil {
			return nil, err
		}
		if strings.TrimSpace(string(line)) == "" {
			continue
		}
		var event struct {
			Type      string
			SurfaceOp any
			Message   struct {
				Role                  string
				Content               any
				RuntimeContextCarrier bool
			}
			Data struct {
				Source  struct{ Kind string }
				Content any
				Message struct{ Content any }
			}
		}
		if err := json.Unmarshal(line, &event); err != nil {
			return nil, err
		}
		var role string
		var body any
		if host == "deepseek_harness" {
			if event.SurfaceOp != nil && event.SurfaceOp != "append" {
				continue
			}
			if event.Type == "user/message" && event.Data.Source.Kind == "user" {
				role, body = "user", event.Data.Content
			}
			if event.Type == "assistant/message" {
				role, body = "assistant", event.Data.Message.Content
			}
		} else if event.Type == "message" && !event.Message.RuntimeContextCarrier {
			role, body = event.Message.Role, event.Message.Content
		}
		if role == "user" || role == "assistant" {
			if m, ok := auditExtraText(role, body, host); ok {
				turns = append(turns, m)
			}
		}
	}
}
