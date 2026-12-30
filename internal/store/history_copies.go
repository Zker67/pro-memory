package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"hash/maphash"
)

func newHistoryCopies() *historyCopies {
	return &historyCopies{seed: maphash.MakeSeed(), children: make(map[int][]historyHit), primary: make(map[int]historyHit)}
}

// A session may contain both side-chain and ordinary turns. Keep offsets,
// never message bodies, for the alternatives needed to fold inherited hits.
type evidenceKey struct {
	host, dir, role string
	digest          [32]byte
}

type parentTurn struct {
	row         int
	id          int64
	fingerprint uint64
}

type historyCopies struct {
	seed     maphash.Seed
	parents  []parentTurn
	children map[int][]historyHit
	primary  map[int]historyHit // best independent fallback in mixed sessions
}

func (c *historyCopies) consider(list []historySummary, i int, t searchTurn, raw, start int, pass rankPass) {
	row := &list[i]
	score := turnScore(raw, t, pass.compound)
	if pass.relaxed {
		score = max(1, score*3/4)
	}
	row.Hits++
	if pass.short {
		score += row.shortBonus(t, raw, start, pass.since)
	}
	better := betterHit(score, t.id, row.evidence)
	if c != nil && !t.child {
		c.parents = append(c.parents, parentTurn{i, t.id, maphash.String(c.seed, t.body)})
	}
	if !better && (c == nil || !t.child && !row.evidence.child) {
		return
	}
	h := historyHit{HistoryExcerpt: HistoryExcerpt{ID: t.id, MatchRole: t.role, Relaxed: pass.relaxed}, start: start, ts: t.ts, score: score, child: t.child}
	if c != nil {
		if t.child {
			h.fingerprint = maphash.String(c.seed, t.body)
			h.digest = sha256.Sum256([]byte(t.body))
			c.children[i] = append(c.children[i], h)
			if better && !row.evidence.child && row.HitID != 0 {
				c.primary[i] = row.evidence
			}
		} else if !better && betterHit(score, t.id, c.primary[i]) {
			// The leading child hit may later turn out to be inherited.
			c.primary[i] = h
		}
	}
	if better {
		row.useHit(h)
	}
}

// Avoid hashing and retaining a full evidence key for every matching turn.
// A fingerprint only rules out unrelated parents. Verify all possible copies
// with the original digest, role and scope, in this same authorized snapshot.
func (c *historyCopies) parentKeys(ctx context.Context, tx *sql.Tx, list []historySummary) (map[evidenceKey]int, error) {
	wanted := make(map[uint64]bool)
	for i, hits := range c.children {
		if list[i].evidence.child {
			for _, h := range hits {
				wanted[h.fingerprint] = true
			}
		}
	}
	if len(wanted) == 0 {
		return nil, nil
	}
	var ids [][2]int64
	for _, p := range c.parents {
		if wanted[p.fingerprint] {
			ids = append(ids, [2]int64{int64(p.row), p.id})
		}
	}
	if len(ids) == 0 {
		return nil, nil
	}
	data, err := json.Marshal(ids)
	if err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT x.value->>0,m.role,m.body FROM json_each(?) x
 CROSS JOIN native_messages m ON m.id=x.value->>1`, string(data))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	parents := make(map[evidenceKey]int)
	var i int
	var role, body string
	for rows.Next() {
		if err := rows.Scan(&i, &role, &body); err != nil {
			return nil, err
		}
		row := &list[i]
		key := evidenceKey{row.Host, row.Project, role, sha256.Sum256([]byte(body))}
		if j, ok := parents[key]; !ok || list[j].latest < row.latest {
			parents[key] = i
		}
	}
	return parents, rows.Err()
}

func (c *historyCopies) fold(ctx context.Context, tx *sql.Tx, list []historySummary) error {
	if len(c.children) == 0 {
		return nil
	}
	parents, err := c.parentKeys(ctx, tx, list)
	if err != nil {
		return err
	}
	for i, hits := range c.children {
		row := &list[i]
		if !row.evidence.child {
			continue
		}
		unique := c.primary[i]
		parent := -1
		for _, h := range hits {
			if j, ok := parents[evidenceKey{row.Host, row.Project, h.MatchRole, h.digest}]; ok {
				if h.ID == row.HitID {
					parent = j
				}
			} else if betterHit(h.score, h.ID, unique) {
				unique = h
			}
		}
		if unique.ID != 0 {
			row.useHit(unique)
		} else if parent >= 0 && parent != i && !row.titleMatch {
			list[parent].collapsed++
			row.Hits = 0
		}
	}
	return nil
}
