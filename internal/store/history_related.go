package store

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/Zker67/pro-memory/internal/historymatch"
)

// A related hit must be an adjacent question and answer, never two remote
// turns, two branches or a pair created by filtering roles out of a thread.
func pairHit(m *historymatch.Matcher, a, b searchTurn) (HistoryExcerpt, bool) {
	if a.role != "user" || b.role != "assistant" || a.child != b.child || a.branch != b.branch || a.owner != b.owner || (b.parent != "" && b.parent != a.message) || b.ts-a.ts > 3600 {
		return HistoryExcerpt{}, false
	}
	if len(a.body) > 2048 {
		return HistoryExcerpt{}, false
	}
	words := m.Words()
	if len(words) < 2 {
		return HistoryExcerpt{}, false
	}
	for _, s := range words {
		if strings.HasPrefix(s, "不") || strings.HasPrefix(s, "没") || strings.HasPrefix(s, "未") {
			return HistoryExcerpt{}, false
		}
	}
	if n, _ := m.Match(a.body); n > 0 {
		return HistoryExcerpt{}, false
	}
	if n, _ := m.Match(b.body); n > 0 {
		return HistoryExcerpt{}, false
	}
	// Limit work on large answers and preserve true offsets in the user text.
	end := min(len(b.body), 1024)
	for end < len(b.body) && !utf8.RuneStart(b.body[end]) {
		end--
	}
	score, start := m.Match(a.body + " " + b.body[:end])
	if score == 0 || start < 0 || start >= len(a.body) {
		return HistoryExcerpt{}, false
	}
	h := excerpt(m, a.id, a.body, start)
	h.RelatedID, h.MatchRole, h.Relaxed = b.id, a.role, true
	return h, true
}

func adjacentSeed(m *historymatch.Matcher) string {
	words := m.Words()
	if len(words) < 2 {
		return ""
	}
	for _, word := range words {
		if strings.HasPrefix(word, "不") || strings.HasPrefix(word, "没") || strings.HasPrefix(word, "未") {
			return ""
		}
	}
	slices.SortStableFunc(words, func(a, b string) int { return len(b) - len(a) })
	if utf8.RuneCountInString(words[0]) < 2 {
		return ""
	}
	return words[0]
}

func relatedTurns(ctx context.Context, tx *sql.Tx, q HistoryRequest, list []historySummary, indexed bool, seed *historymatch.Matcher) error {
	type anchor struct {
		i int
		t searchTurn
	}
	var seeds []anchor
	const maxSeeds = 128
	trim := func() {
		slices.SortFunc(seeds, func(a, b anchor) int {
			if d := cmp.Compare(b.t.ts, a.t.ts); d != 0 {
				return d
			}
			return cmp.Compare(b.t.id, a.t.id)
		})
		seeds = seeds[:min(len(seeds), maxSeeds)]
	}
	err := searchCandidates(ctx, tx, q, list, indexed, seed, func(i int, t searchTurn) {
		if list[i].Hits > 0 || list[i].titleMatch {
			return
		}
		if n, _ := seed.Match(t.body); n > 0 {
			// Never retain full transcripts while choosing recent seeds.
			t.body = ""
			seeds = append(seeds, anchor{i, t})
			if len(seeds) == 2*maxSeeds {
				trim()
			}
		}
	})
	if err != nil {
		return err
	}
	if len(seeds) == 0 {
		return nil
	}
	trim()
	// Find each seed's nearest visible neighbor before filtering roles or
	// dates. Keep the original seed order without sorting full bodies in SQL.
	keys := make([][2]any, len(seeds))
	for i, x := range seeds {
		keys[i] = [2]any{x.t.id, list[x.i].Project}
	}
	data, err := json.Marshal(keys)
	if err != nil {
		return err
	}
	const neighbor = `SELECT id FROM native_messages WHERE host=a.host AND root=a.root AND session=a.session
 AND ` + historyProject + `=(x.value->>1) AND ` + historyVisible + ` AND (ts,id)`
	rows, err := tx.QueryContext(ctx, `SELECT x.key,a.branch,a.owner,a.message_id,a.parent,a.body,
 b.id,b.ts,b.role,b.subagent,b.body,b.branch,b.owner,b.message_id,b.parent
 FROM json_each(?) x CROSS JOIN native_messages a ON a.id=(x.value->>0)
 CROSS JOIN native_messages b ON b.id=CASE WHEN a.role='assistant'
 THEN (`+neighbor+`<(a.ts,a.id) ORDER BY ts DESC,id DESC LIMIT 1)
 ELSE (`+neighbor+`>(a.ts,a.id) ORDER BY ts,id LIMIT 1) END
 WHERE a.role<>b.role AND a.subagent=b.subagent AND a.owner=b.owner AND a.branch=b.branch`, string(data))
	if err != nil {
		return err
	}
	defer rows.Close()
	best := make(map[int]int)
	for rows.Next() {
		var a, b searchTurn
		var key int
		if err := rows.Scan(&key, &a.branch, &a.owner, &a.message, &a.parent, &a.body,
			&b.id, &b.ts, &b.role, &b.child, &b.body, &b.branch, &b.owner, &b.message, &b.parent); err != nil {
			return err
		}
		x := seeds[key]
		if prev, ok := best[x.i]; ok && prev < key || !q.allowsTime(b.ts) {
			continue
		}
		a.id, a.ts, a.role, a.child = x.t.id, x.t.ts, x.t.role, x.t.child
		if a.role == "assistant" {
			a, b = b, a
		}
		if h, ok := pairHit(q.Matcher, a, b); ok {
			best[x.i] = key
			row := &list[x.i]
			row.evidence = historyHit{HistoryExcerpt: h, score: 80, child: a.child}
			row.Hits, row.HitID, row.Snippet, row.matchOffset = 1, h.ID, h.Snippet, h.CharOffset
		}
	}
	return rows.Err()
}
