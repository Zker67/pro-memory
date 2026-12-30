package native

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Zker67/pro-memory/internal/redact"
)

// Explicitly opted-in, aggregate-only local audit. Never save fixtures,
// log source paths or include actual text in assertions.
type auditExtraTurn struct {
	Role     string
	Digest   [32]byte
	ReplayOf int // one-based position in the physical log; zero for original events
}
type auditExtraStats struct {
	Files, Users, Answers, ReadErrors, CountErrors, OrderErrors, TextErrors, DuplicateIDs, WithProject, WithTime, Mirrored int
	SourceReplays, TerminalOnly                                                                                            int
}
type auditExtraFile struct {
	path     string
	size     int64
	modified time.Time
}

func (s *auditExtraStats) check(want []auditExtraTurn, run func(func(Record) error) error) {
	s.Files++
	index := 0
	seen := map[[32]byte]bool{}
	// Check every physical row, including replayed source events. Such a
	// row must resolve to a previously verified visible turn; it must not
	// generate a second native message.
	checkReplays := func() {
		for index < len(want) && want[index].ReplayOf != 0 {
			prev := want[index].ReplayOf - 1
			if prev < 0 || prev >= index || want[prev].Role != want[index].Role {
				s.OrderErrors++
			} else if want[prev].Digest != want[index].Digest {
				s.TextErrors++
			}
			s.SourceReplays++
			index++
		}
	}
	err := run(func(r Record) error {
		checkReplays()
		id := sha256.Sum256([]byte(r.Session + "\x00" + r.Role + "\x00" + r.ID))
		if seen[id] {
			s.DuplicateIDs++
		}
		seen[id] = true
		if r.CWD != "" && filepath.IsAbs(r.CWD) {
			s.WithProject++
		}
		if r.Timestamp != 0 {
			s.WithTime++
		}
		if index < len(want) {
			if want[index].Role != r.Role {
				s.OrderErrors++
			}
			if want[index].Digest != sha256.Sum256([]byte(r.Text)) {
				s.TextErrors++
			}
		}
		index++
		return nil
	})
	checkReplays()
	if err != nil {
		s.ReadErrors++
	}
	if len(want) != index {
		s.CountErrors++
	}
	for _, m := range want {
		if m.ReplayOf != 0 {
			continue
		}
		if m.Role == "user" {
			s.Users++
		} else {
			s.Answers++
		}
	}
}

// Cursor records the timestamp of an image-only user turn in its own text
// block. It is a clock for the reply, not a question.
var auditCursorMarker = regexp.MustCompile(`^<timestamp>\s*[A-Za-z]+, [A-Za-z]{3} [0-9]{1,2}, [0-9]{4}, [0-9]{1,2}:[0-9]{2} [AP]M \(UTC[+-][0-9]{1,2}(:[0-9]{2})?\)\s*</timestamp>$`)

var auditExtraHidden = regexp.MustCompile("(?is)<system-reminder>.*?</system-reminder>|<ADDITIONAL_METADATA>.*?</ADDITIONAL_METADATA>|<EPHEMERAL_MESSAGE>.*?</EPHEMERAL_MESSAGE>|<HOOK_OUTPUT>.*?</HOOK_OUTPUT>|<SYSTEM_MESSAGE>.*?</SYSTEM_MESSAGE>|<USER_SETTINGS_CHANGE>.*?</USER_SETTINGS_CHANGE>")

func auditExtraText(role string, content any, host string) (auditExtraTurn, bool) {
	var parts []string
	appendText := func(v any) {
		text, _ := v.(string)
		if role == "user" && (host == "antigravity" || host == "factory") {
			text = auditExtraHidden.ReplaceAllString(text, "")
		}
		if text = strings.TrimSpace(text); text != "" {
			parts = append(parts, text)
		}
	}
	if blocks, ok := content.([]any); ok {
		for _, item := range blocks {
			b, _ := item.(map[string]any)
			if (b["type"] == "text" || host == "gemini" && b["type"] == nil) && b["thought"] != true {
				appendText(b["text"])
			}
		}
	} else {
		appendText(content)
	}
	body := strings.Join(parts, "\n")
	if host == "cursor" && role == "user" && auditCursorMarker.MatchString(body) {
		return auditExtraTurn{}, false
	}
	if role == "user" {
		for _, tag := range []string{"user_query", "USER_REQUEST"} {
			if _, rest, found := strings.Cut(body, "<"+tag+">"); found {
				body, _, _ = strings.Cut(rest, "</"+tag+">")
			}
		}
	}
	body, _, _ = strings.Cut(body, redact.InjectOpenTag)
	body = strings.TrimSpace(redact.Sanitize(body))
	return auditExtraTurn{Role: role, Digest: sha256.Sum256([]byte(body))}, body != ""
}

func auditExtraRows(path string, visit func(map[string]any) error) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	if strings.HasSuffix(path, ".json") {
		var row map[string]any
		if err := json.NewDecoder(f).Decode(&row); err != nil {
			return err
		}
		return visit(row)
	}
	br := bufio.NewReader(f)
	for {
		data, err := br.ReadBytes('\n')
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		if len(bytes.TrimSpace(data)) == 0 {
			continue
		}
		var row map[string]any
		if err := json.Unmarshal(data, &row); err != nil {
			return err
		}
		if err := visit(row); err != nil {
			return err
		}
	}
}

func auditExtraWant(host, path string, s *auditExtraStats) ([]auditExtraTurn, error) {
	var want []auditExtraTurn
	add := func(role string, data any) {
		if role == "user" || role == "assistant" {
			if turn, ok := auditExtraText(role, data, host); ok {
				want = append(want, turn)
			}
		}
	}
	var gm []map[string]any
	byID := map[string]int{}
	var peers map[string]string
	observed := make(map[[32]byte]int)
	hasTerminal := false
	step := func(r map[string]any) string {
		return fmt.Sprint(r["type"], ":", r["created_at"], ":", r["step_index"])
	}
	err := auditExtraRows(path, func(r map[string]any) error {
		switch host {
		case "gemini":
			if set, ok := r["$set"].(map[string]any); ok {
				r = set
			}
			if r["$patch"] != nil || r["$rewindTo"] != nil {
				return errExtraFormat
			}
			if list, ok := r["messages"].([]any); ok {
				gm = nil
				clear(byID)
				for _, raw := range list {
					m, _ := raw.(map[string]any)
					gm = append(gm, m)
					if id, ok := m["id"].(string); ok {
						byID[id] = len(gm) - 1
					}
				}
			} else if id, ok := r["id"].(string); ok {
				if i, found := byID[id]; found {
					gm[i] = r
				} else {
					byID[id] = len(gm)
					gm = append(gm, r)
				}
			}
		case "antigravity":
			var role string
			if r["type"] == "USER_INPUT" && r["source"] == "USER_EXPLICIT" {
				role = "user"
			}
			if r["type"] == "PLANNER_RESPONSE" && r["source"] == "MODEL" {
				role = "assistant"
			}
			if role == "" {
				return nil
			}
			body, _ := r["content"].(string)
			if filepath.Base(path) == "transcript.jsonl" && strings.Contains(body, "<truncated ") {
				if peers == nil {
					peers = map[string]string{}
					full := filepath.Join(filepath.Dir(path), "transcript_full.jsonl")
					if realPath(full) {
						if err := auditExtraRows(full, func(other map[string]any) error { peers[step(other)], _ = other["content"].(string); return nil }); err != nil {
							return err
						}
					}
				}
				if text := peers[step(r)]; text != "" {
					body = text
					s.Mirrored++
				}
			}
			before := len(want)
			add(role, body)
			if len(want) > before && r["step_index"] != nil && r["created_at"] != nil {
				// Compare the entire decoded source object, not the adapter's
				// message identity, timestamp rounding or filtered body.
				raw, err := json.Marshal(r)
				if err != nil {
					return err
				}
				fingerprint := sha256.Sum256(raw)
				if prev := observed[fingerprint]; prev != 0 {
					want[before].ReplayOf = prev
				} else {
					observed[fingerprint] = before + 1
				}
			}
		default:
			if host == "cursor" && r["type"] == "turn_ended" {
				hasTerminal = true
			}
			if r["isMeta"] == true || r["isCompactSummary"] == true {
				return nil
			}
			m, _ := r["message"].(map[string]any)
			role, _ := r["role"].(string)
			if role == "" {
				role, _ = m["role"].(string)
			}
			add(role, m["content"])
		}
		return nil
	})
	if hasTerminal && len(want) == 0 {
		s.TerminalOnly++
	}
	for _, m := range gm {
		if m["type"] == "gemini" {
			add("assistant", m["content"])
		} else if m["type"] == "user" {
			add("user", m["content"])
		}
	}
	return want, err
}

func TestRealExtra(t *testing.T) {
	mode := os.Getenv("PRO_MEMORY_TEST_REAL_EXTRA")
	if mode != "sample" && mode != "all" {
		t.Skip("requires explicit local read-only fixture access")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal("home unavailable")
	}
	for _, tc := range []struct{ host, rel string }{{"gemini", ".gemini/tmp"}, {"factory", ".factory/sessions"}, {"cursor", ".cursor/projects"}, {"antigravity", ".gemini/antigravity/brain"}} {
		t.Run(tc.host, func(t *testing.T) {
			root := filepath.Join(home, tc.rel)
			if !realPath(root) {
				t.Skip("source unavailable")
			}
			var files []auditExtraFile
			err := filepath.WalkDir(root, func(path string, d fs.DirEntry, e error) error {
				if e != nil {
					return e
				}
				if !d.Type().IsRegular() || !matchExtra(tc.host, path) || filepath.Ext(path) == ".vscdb" {
					return nil
				}
				info, e := d.Info()
				if e != nil {
					return e
				}
				files = append(files, auditExtraFile{path, info.Size(), info.ModTime()})
				return nil
			})
			if err != nil {
				t.Fatal("cannot enumerate authorized root")
			}
			slices.SortFunc(files, func(a, b auditExtraFile) int { return b.modified.Compare(a.modified) })
			var stats auditExtraStats
			for _, f := range files {
				if mode == "sample" && tc.host != "gemini" && (stats.Files >= 12 || f.size > 2<<20) {
					continue
				}
				if !realPath(f.path) {
					t.Fatal("unsafe source")
				}
				want, err := auditExtraWant(tc.host, f.path, &stats)
				if err != nil {
					stats.ReadErrors++
					continue
				}
				stats.check(want, func(emit func(Record) error) error {
					_, err := parseExtra(context.Background(), tc.host, f.path, root, Cursor{}, f.size, emit)
					return err
				})
			}
			stats.result(t)
		})
	}
	t.Run("cursor-global", auditExtraDB)
}

func (s *auditExtraStats) result(t *testing.T) {
	t.Logf("aggregate %+v", *s)
	if s.Files == 0 || s.ReadErrors+s.CountErrors+s.OrderErrors+s.TextErrors+s.DuplicateIDs != 0 {
		t.Fail()
	}
}

// The opt-in audit never creates sidecars or opens a database with active
// journals. Only inspect a bounded selection from the global composer index.
func auditExtraDB(t *testing.T) {
	base := os.Getenv("APPDATA")
	if !filepath.IsAbs(base) {
		t.Skip("source unavailable")
	}
	path := filepath.Join(base, "Cursor", "User", "globalStorage", "state.vscdb")
	if !realPath(path) {
		t.Skip("source unavailable")
	}
	verify := func() fs.FileInfo {
		for _, suffix := range []string{"-wal", "-shm", "-journal"} {
			if _, err := os.Lstat(path + suffix); !os.IsNotExist(err) {
				t.Skip("active sidecar")
			}
		}
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal("stat failed")
		}
		return info
	}
	before := verify()
	uri := url.URL{Scheme: "file", Path: "/" + strings.TrimPrefix(filepath.ToSlash(path), "/"), RawQuery: "mode=ro&immutable=1"}
	db, err := sql.Open("sqlite", uri.String())
	if err != nil {
		t.Fatal("open failed")
	}
	defer db.Close()
	ctx := context.Background()
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		t.Fatal("read transaction unavailable")
	}
	defer tx.Rollback()
	rows, err := tx.Query("SELECT key,value FROM cursorDiskKV WHERE key GLOB 'composerData:*' LIMIT 96")
	if err != nil {
		t.Fatal("unsupported schema")
	}
	defer rows.Close()
	var stats auditExtraStats
	for rows.Next() {
		var key string
		var raw []byte
		if rows.Scan(&key, &raw) != nil {
			t.Fatal("metadata unavailable")
		}
		var obj map[string]any
		if json.Unmarshal(raw, &obj) != nil {
			stats.ReadErrors++
			continue
		}
		id := strings.TrimPrefix(key, "composerData:")
		headers, _ := obj["fullConversationHeadersOnly"].([]any)
		if len(headers) == 0 || len(headers) > 80 {
			continue
		}
		var want []auditExtraTurn
		for _, h := range headers {
			item, _ := h.(map[string]any)
			bid, _ := item["bubbleId"].(string)
			var body []byte
			if tx.QueryRow("SELECT value FROM cursorDiskKV WHERE key=?", "bubbleId:"+id+":"+bid).Scan(&body) != nil {
				stats.ReadErrors++
				continue
			}
			var msg struct {
				Type          int
				Text, RawText string
			}
			if json.Unmarshal(body, &msg) != nil {
				stats.ReadErrors++
				continue
			}
			role := "assistant"
			if msg.Type == 1 {
				role = "user"
			}
			if msg.Text == "" {
				msg.Text = msg.RawText
			}
			if turn, ok := auditExtraText(role, msg.Text, "cursor"); ok {
				want = append(want, turn)
			}
		}
		stats.check(want, func(emit func(Record) error) error { return cursorEmit(ctx, tx, id, "", obj, emit) })
		if stats.Files >= 8 {
			break
		}
	}
	if rows.Err() != nil {
		t.Fatal("index read failed")
	}
	after := verify()
	if before.Size() != after.Size() || !before.ModTime().Equal(after.ModTime()) {
		t.Skip("source changed")
	}
	stats.result(t)
}
