package recall

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"sync"
	"time"
)

const (
	stageRoute  = "project_route"
	stageRank   = "memory_rank"
	stageShared = "route_rank"
	stageVerify = "memory_verify"
	stageWrite  = "write_check"
	usageFile   = "jev-usage.jsonl"
)

// JevUsage describes a single HTTP attempt, including fallbacks. No prompts,
// candidate IDs, session identifiers, URLs or error bodies belong here.
type JevUsage struct {
	At           time.Time `json:"at"`
	Model        string    `json:"model"`
	Stage        string    `json:"stage"`
	InputTokens  *int64    `json:"input_tokens"`
	RequestBytes int       `json:"request_bytes"`
	HTTPStatus   int       `json:"http_status"`
	Failed       bool      `json:"failed,omitempty"`
	ElapsedMS    int64     `json:"elapsed_ms"`
	RouteShare   float64   `json:"route_share,omitempty"`
}

// Model identifiers also come from arbitrary upstream proxies.
var publicModel = regexp.MustCompile(`^jev-(latest|[0-9]{1,3}(\.[0-9]{1,3}){0,3})$`)

func usageModel(s string) string {
	if publicModel.MatchString(s) {
		return s
	}
	return "other"
}

// Billing is per request. Attribute shared tokens only for the optional
// estimate, in proportion to the UTF-8 lengths of the two sets of row values.
func routeShare(state map[string]any) float64 {
	projects, _ := state["projects"].(map[string][5]any)
	facts, _ := state["candidates"].(map[string][5]string)
	var p, f int
	for id, row := range projects {
		p += len(id)
		for _, field := range row {
			if s, ok := field.(string); ok {
				p += len(s)
			}
		}
	}
	for id, row := range facts {
		f += len(id)
		for _, field := range row {
			f += len(field)
		}
	}
	if p == 0 || f == 0 {
		return 0.5
	}
	return float64(p) / float64(p+f)
}

// Decode independently: missing, malformed or negative usage must not
// invalidate otherwise usable answers. An explicit zero is a real reading.
func reportedInput(raw json.RawMessage) *int64 {
	var usage struct {
		Input *int64 `json:"input_tokens"`
	}
	if len(raw) == 0 || json.Unmarshal(raw, &usage) != nil || usage.Input == nil || *usage.Input < 0 {
		return nil
	}
	return usage.Input
}

type usageBufferKey struct{}

type usageBuffer struct {
	mu   sync.Mutex
	rows []JevUsage
	done chan struct{}
	home string
}

// BufferJevUsage overlaps the one append with card delivery. The CLI only
// waits after stdout and must still exit if the disk is slow or unavailable.
func BufferJevUsage(ctx context.Context, home string) (context.Context, func()) {
	buf := &usageBuffer{home: home}
	return context.WithValue(ctx, usageBufferKey{}, buf), func() {
		if done := buf.start(); done != nil {
			select {
			case <-done:
			case <-time.After(2 * time.Millisecond):
			}
		}
	}
}

func (b *usageBuffer) start() <-chan struct{} {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.done == nil && len(b.rows) > 0 {
		b.done = make(chan struct{})
		rows := b.rows
		b.rows = nil
		go func() {
			defer close(b.done)
			appendUsage(b.home, rows)
		}()
	}
	return b.done
}

func recordUsage(ctx context.Context, home string, u JevUsage) {
	if buf, ok := ctx.Value(usageBufferKey{}).(*usageBuffer); ok {
		buf.mu.Lock()
		buf.rows = append(buf.rows, u)
		buf.mu.Unlock()
		return
	}
	appendUsage(home, []JevUsage{u})
}

func appendUsage(home string, rows []JevUsage) {
	if home == "" || len(rows) == 0 {
		return
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	for _, row := range rows {
		if enc.Encode(row) != nil {
			return
		}
	}
	// The store already owns the home directory. Do not create or repair
	// anything on the user's behalf if logging is unavailable.
	f, err := os.OpenFile(filepath.Join(home, usageFile), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.Write(buf.Bytes())
}

func (u JevUsage) valid() bool {
	if u.At.IsZero() || u.RequestBytes <= 0 || u.ElapsedMS < 0 || (u.InputTokens != nil && *u.InputTokens < 0) || (u.HTTPStatus != 0 && (u.HTTPStatus < 100 || u.HTTPStatus > 599)) {
		return false
	}
	switch u.Stage {
	case stageShared:
		return u.RouteShare > 0 && u.RouteShare < 1
	case stageRoute, stageRank, stageVerify, stageWrite:
		return u.RouteShare == 0
	}
	return false
}

// ReadJevUsage streams records without including raw log lines in diagnostics.
func ReadJevUsage(home string, since time.Time, visit func(JevUsage)) (int, error) {
	f, err := os.Open(filepath.Join(home, usageFile))
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	defer f.Close()
	skipped := 0
	scan := bufio.NewScanner(f)
	for scan.Scan() {
		var u JevUsage
		if json.Unmarshal(scan.Bytes(), &u) != nil || !u.valid() {
			skipped++
			continue
		}
		if u.At.Before(since) {
			continue
		}
		u.Model = usageModel(u.Model)
		visit(u)
	}
	return skipped, scan.Err()
}
