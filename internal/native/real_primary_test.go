package native

import (
	"bufio"
	"crypto/sha256"
	"encoding/json"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/Zker67/pro-memory/internal/redact"
	"github.com/klauspost/compress/zstd"
)

// This test requires an explicit opt-in and reports aggregates only. Never
// pass real transcript values, paths, or filesystem errors to testing.T.
type primarySample struct {
	path string
	size int64
	when time.Time
	cut  int64
}

// Decode the host schema separately from the adapters. In particular, echoed
// event_msg records are counted independently of canonical response_item rows.
type auditPrimaryRow struct {
	Type                     string
	Ordinal                  int64
	IsMeta, IsCompactSummary bool
	Message                  struct {
		Role    string
		Content json.RawMessage
	}
	Payload struct {
		Type, Role, Message string
		Content             json.RawMessage
		Session             string `json:"session_id"`
		Base                *struct {
			Thread string `json:"thread_id"`
			End    int64  `json:"end_ordinal_exclusive"`
			Offset int64  `json:"end_byte_offset"`
		} `json:"history_base"`
	}
}

func (s primarySample) visit(limit int64, visit func(auditPrimaryRow) bool) bool {
	if !realPath(s.path) {
		return false
	}
	file, err := os.Open(s.path)
	if err != nil {
		return false
	}
	defer file.Close()
	var src io.Reader = io.LimitReader(file, s.size)
	if strings.HasSuffix(s.path, ".zst") {
		zr, err := zstd.NewReader(src, zstd.WithDecoderConcurrency(1), zstd.WithDecoderMaxMemory(128<<20))
		if err != nil {
			return false
		}
		defer zr.Close()
		src = zr
	}
	if s.cut > 0 {
		src = io.LimitReader(src, s.cut)
	}
	budget := &io.LimitedReader{R: src, N: limit}
	r := bufio.NewReaderSize(budget, 65536)
	for {
		b, err := r.ReadBytes('\n')
		if err != nil {
			return err == io.EOF && len(b) == 0 && budget.N > 0
		}
		var row auditPrimaryRow
		if json.Unmarshal(b, &row) != nil {
			return false
		}
		if !visit(row) {
			return true
		}
	}
}

// Some Codex input blocks start with an IDE-generated file list. Count
// only the request following the heading, retaining all subsequent lines.
func auditRequest(v string) string {
	header, rest, ok := strings.Cut(v, "\n")
	if !ok || (strings.TrimSpace(header) != "# Context from my IDE setup:" && strings.TrimSpace(header) != "# Files mentioned by the user:") {
		return v
	}
	for rest != "" {
		var line string
		line, rest, _ = strings.Cut(rest, "\n")
		if strings.TrimSpace(strings.TrimLeft(line, "#")) == "My request for Codex:" {
			return strings.TrimSpace(rest)
		}
	}
	return v
}

func TestAuditIDEMessageBoundaries(t *testing.T) {
	for _, header := range []string{"# Files mentioned by the user:", "# Context from my IDE setup:"} {
		preface := header + "\r\nfixture.go\r\n"
		request := "请处理这一段\n# 第二行"
		raw, err := json.Marshal([]map[string]string{{"type": "input_text", "text": preface + "## My request for Codex:\r\n" + request}})
		if err != nil || auditPrimaryContent(raw) != request || auditRequest(preface) != preface || auditRequest(request) != request {
			t.Fatal("incorrect IDE request boundary")
		}
	}
}

func auditPrimaryContent(raw json.RawMessage) string {
	var body string
	if json.Unmarshal(raw, &body) == nil {
		v := strings.TrimSpace(redact.Sanitize(body))
		for _, tag := range []string{"system-reminder", "task-notification", "local-command-stdout", "ide_opened_file", "ide_selection"} {
			if strings.HasPrefix(v, "<"+tag+">") {
				_, tail, _ := strings.Cut(v, "</"+tag+">")
				v = strings.TrimSpace(tail)
			}
		}
		return auditRequest(v)
	}
	var blocks []struct{ Type, Text string }
	if json.Unmarshal(raw, &blocks) != nil {
		return ""
	}
	var texts []string
	for _, b := range blocks {
		if b.Type != "input_text" && b.Type != "output_text" && b.Type != "text" {
			continue
		}
		text := strings.TrimSpace(redact.Sanitize(b.Text))
		if b.Type == "input_text" {
			text = auditRequest(text)
		}
		if text == "" {
			continue
		}
		skip := false
		for _, prefix := range []string{"<environment_context>", "# AGENTS.md instructions", "<permissions ", "<INSTRUCTIONS>", "<skills_instructions>", "<user_instructions>", "<subagent_notification>", "<turn_aborted>", "<system-reminder>", "<task-notification>", "<image ", "<in-app-browser-context", "<user_action>", "<collaboration_mode>", "<external_codex_apps_open_page>"} {
			if strings.HasPrefix(text, prefix) {
				skip = true
				break
			}
		}
		if !skip {
			texts = append(texts, text)
		}
	}
	return strings.Join(texts, "\n")
}

type auditPrimaryStats struct {
	Files, Incomplete, ParseErrors             int
	User, Assistant, EventUser, EventAssistant int
	ActualUser, ActualAssistant, DuplicateIDs  int
	CountsDiffer, OrderDiffer, TextDiffer      int
}

func auditPrimarySample(t *testing.T, s primarySample, host string, stats *auditPrimaryStats) {
	type item struct {
		role string
		sum  [32]byte
	}
	var expected, events, actual []item
	complete := s.visit(12<<20, func(row auditPrimaryRow) bool {
		var role, text string
		if host == "codex" {
			p := row.Payload
			if row.Type == "event_msg" && (p.Type == "user_message" || p.Type == "agent_message") {
				role = "user"
				if p.Type == "agent_message" {
					role = "assistant"
				}
				if v := strings.TrimSpace(redact.Sanitize(p.Message)); v != "" {
					events = append(events, item{role, sha256.Sum256([]byte(v))})
				}
			}
			if row.Type != "response_item" || p.Type != "message" {
				return true
			}
			role, text = p.Role, auditPrimaryContent(p.Content)
		} else {
			if row.IsMeta || row.IsCompactSummary || row.Type != "assistant" && row.Type != "user" {
				return true
			}
			role, text = row.Message.Role, auditPrimaryContent(row.Message.Content)
		}
		if text != "" && (role == "user" || role == "assistant") {
			expected = append(expected, item{role, sha256.Sum256([]byte(text))})
		}
		return true
	})
	if !complete {
		stats.Incomplete++
		return
	}
	if len(expected) == 0 {
		expected = events
	}
	ids := map[string]bool{}
	_, err := parsePrimary(t.Context(), host, s.path, Cursor{}, s.size, func(r Record) error {
		actual = append(actual, item{r.Role, sha256.Sum256([]byte(r.Text))})
		if ids[r.ID] {
			stats.DuplicateIDs++
		}
		ids[r.ID] = true
		return nil
	})
	if err != nil {
		stats.ParseErrors++
		return
	}
	stats.Files++
	for _, i := range expected {
		if i.role == "user" {
			stats.User++
		} else {
			stats.Assistant++
		}
	}
	for _, i := range actual {
		if i.role == "user" {
			stats.ActualUser++
		} else {
			stats.ActualAssistant++
		}
	}
	for _, i := range events {
		if i.role == "user" {
			stats.EventUser++
		} else {
			stats.EventAssistant++
		}
	}
	if len(expected) != len(actual) {
		stats.CountsDiffer++
		return
	}
	for i, item := range expected {
		if actual[i].role != item.role {
			stats.OrderDiffer++
			return
		}
		if actual[i].sum != item.sum {
			stats.TextDiffer++
			return
		}
	}
}

func TestRealPrimary(t *testing.T) {
	if os.Getenv("PRO_MEMORY_TEST_REAL_PRIMARY") != "1" {
		t.Skip("requires explicit read-only local fixture access")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal("home unavailable")
	}
	groups := map[string][]primarySample{}
	var volumes []primarySample
	all := map[string]primarySample{}
	for i, root := range []string{".codex/sessions", ".codex/archived_sessions", ".claude/projects"} {
		base := filepath.Join(home, root)
		if !realPath(base) {
			continue
		}
		err := filepath.WalkDir(base, func(path string, d fs.DirEntry, e error) error {
			if e != nil || d.IsDir() || !d.Type().IsRegular() {
				return nil
			}
			name := d.Name()
			if !strings.HasSuffix(name, ".jsonl") && !strings.HasSuffix(name, ".jsonl.zst") {
				return nil
			}
			fi, e := d.Info()
			if e != nil {
				return nil
			}
			candidate := primarySample{path: path, size: fi.Size(), when: fi.ModTime()}
			name = strings.TrimSuffix(strings.TrimSuffix(name, ".zst"), ".jsonl")
			if i < 2 && len(name) >= 36 {
				all[name[len(name)-36:]] = candidate
			}
			if i < 2 && len(name) > 37 && name[len(name)-37] == '_' {
				volumes = append(volumes, candidate)
				return nil
			}
			label := []string{"codex", "archive", "claude"}[i]
			limit := int64(3 << 20)
			if strings.HasSuffix(path, ".zst") {
				label += "-zst"
				limit = 400 << 10
			}
			if i == 2 && strings.Contains(filepath.ToSlash(path), "/subagents/") {
				label += "-worker"
			}
			if candidate.size > 0 && candidate.size < 20<<10 {
				if i == 2 {
					groups["claude-small"] = append(groups["claude-small"], candidate)
				} else {
					groups["codex-small"] = append(groups["codex-small"], candidate)
				}
			} else if candidate.size >= 20<<10 && candidate.size <= limit {
				groups[label] = append(groups[label], candidate)
			}
			return nil
		})
		if err != nil {
			t.Fatal("cannot enumerate authorized transcript root")
		}
	}
	links, verified := 0, 0
	cuts := map[string]int64{}
	for _, v := range volumes {
		ok := v.visit(1<<20, func(row auditPrimaryRow) bool {
			b := row.Payload.Base
			if b == nil {
				return false
			}
			links++
			prev, found := all[b.Thread]
			if !found || row.Ordinal != b.End || b.Offset <= 0 || row.Payload.Session == "" || !realPath(prev.path) {
				return false
			}
			cut, err := primaryVolumes{}.boundary(prev.path)
			if err != nil || cut == nil || cut.Offset != b.Offset || cut.End != b.End {
				return false
			}
			cuts[prev.path] = b.Offset
			if b.Offset <= 12<<20 {
				prev.cut = b.Offset
				groups["volumes"] = append(groups["volumes"], prev)
			}
			verified++
			return false
		})
		if !ok {
			t.Error("unreadable volume header")
		}
	}
	t.Logf("volume headers=%d links=%d verified=%d", len(volumes), links, verified)
	if links != verified {
		t.Error("broken volume chain")
	}
	total := 0
	for _, label := range []string{"codex", "codex-zst", "archive", "archive-zst", "claude", "claude-worker", "claude-small", "codex-small", "volumes"} {
		list := groups[label]
		if len(list) == 0 {
			continue
		}
		sort.Slice(list, func(i, j int) bool { return list[i].when.Before(list[j].when) })
		host := "codex"
		if strings.HasPrefix(label, "claude") {
			host = "claude"
		}
		var stats auditPrimaryStats
		n := min(len(list), 20)
		for i := range n {
			s := list[i*(len(list)-1)/max(1, n-1)]
			if s.cut == 0 && cuts[s.path] > 0 {
				continue
			}
			auditPrimarySample(t, s, host, &stats)
		}
		t.Logf("%s %+v", label, stats)
		if stats.Files == 0 || stats.ParseErrors+stats.CountsDiffer+stats.OrderDiffer+stats.TextDiffer+stats.DuplicateIDs > 0 {
			t.Errorf("%s comparison failed", label)
		}
		total += stats.Files
	}

	if total == 0 {
		t.Fatal("no complete transcripts found")
	}
}
