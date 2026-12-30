package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"
	"strings"

	"github.com/Zker67/pro-memory/internal/historymatch"
)

type historyHit struct {
	HistoryExcerpt
	score       int
	start       int // byte offset, decoded only for the returned page
	ts          int64
	child       bool
	digest      [32]byte
	fingerprint uint64
}

type searchTurn struct {
	id, ts                         int64
	role, body                     string
	branch, owner, message, parent string
	child, partial                 bool
}

// Prefer the original question over a long answer quoting a fragment. Repeated
// mentions in the same transcript are supporting evidence, not extra results.
func turnScore(raw int, t searchTurn, compound bool) int {
	// Treat normal-length prompts similarly, so a few characters do not
	// outweigh a newer conversation. Large pasted logs often contain literal
	// copies of multi-word requests without actually discussing them.
	length := len(t.body)
	if raw >= 900 {
		length = max(320, length)
	}
	score := raw + 110*160/(160+length)
	if compound && len(t.body) > 4096 {
		score -= min(425, (len(t.body)-4096)/32)
	}
	if t.role == "user" {
		score += 105
		if compound {
			score += 105
		}
	}
	if t.child {
		score -= 85
	}
	return max(1, score)
}

func (row *historySummary) useHit(hit historyHit) {
	row.evidence = hit
	row.HitID, row.Snippet, row.matchOffset = hit.ID, hit.Snippet, hit.CharOffset
}

func betterHit(score int, id int64, current historyHit) bool {
	return current.ID == 0 || score > current.score || score == current.score && id < current.ID
}

type rankPass struct {
	compound, short, relaxed bool
	since                    int64
}

// A short query often occurs in generated metadata and status logs. Prefer
// actual standalone prompts, direct questions and a conversation's subject.
// Do not strip anything from the underlying message or change its offsets.
func (row *historySummary) shortBonus(t searchTurn, raw, start int, since int64) int {
	score := 0
	if since > 0 && t.ts < since {
		score -= 70
	}
	if start > 384 {
		score -= 20
	}
	if t.child {
		// A delegated prompt may contain an exact copy of the question.
		// It stays searchable but cannot attest to another user request.
		return score
	}
	if generatedEnvelope(t.body) {
		return score - 250
	}
	if t.partial {
		return score
	}
	if t.role != "user" {
		row.answerHit = row.answerHit || t.role == "assistant"
		return score
	}
	// Mirrored files can number the same turn differently. Count a timestamp
	// once for supporting evidence, never remove a message or change its UID.
	if t.ts > 0 && row.userHits < len(row.userTimes) && !slices.Contains(row.userTimes[:row.userHits], t.ts) {
		row.userTimes[row.userHits] = t.ts
		row.userHits++
	}
	if raw == 1200 {
		return score + 100
	}
	if t.ts == row.FirstTS {
		score += 8
	}
	if start == 0 {
		score += 6
	}
	if len(t.body) <= 512 && questionAt(t.body, start) {
		score += 24
	}
	return score
}

func generatedEnvelope(body string) bool {
	body = strings.TrimSpace(body)
	if !strings.HasPrefix(body, "<") {
		return false
	}
	return strings.HasPrefix(body, "<recommended_plugins>") && strings.HasSuffix(body, "</recommended_plugins>") ||
		strings.HasPrefix(body, "<environment_context>") && strings.HasSuffix(body, "</environment_context>") ||
		strings.HasPrefix(body, "<system-reminder>") && strings.HasSuffix(body, "</system-reminder>")
}

func questionAt(body string, start int) bool {
	// A question elsewhere in a pasted log is not a question about this hit.
	line := body[strings.LastIndexByte(body[:start], '\n')+1:]
	line, _, _ = strings.Cut(line, "\n")
	return strings.ContainsAny(line, "?？") || strings.Contains(line, "怎么") || strings.Contains(line, "如何") || strings.HasSuffix(line, "吗")
}

func rankMessages(ctx context.Context, tx *sql.Tx, q HistoryRequest, list []historySummary, indexed bool, roots map[string]string) ([]historySummary, error) {
	m := q.Matcher
	short := m.ShortTerm()
	var copies *historyCopies
	if !q.IncludeDuplicates && !q.PromptsOnly {
		copies = newHistoryCopies()
	}
	pass := func(m *historymatch.Matcher, relaxed bool) error {
		mode := rankPass{short: short, compound: len(m.Words()) > 1, relaxed: relaxed, since: q.Since}
		return searchCandidates(ctx, tx, q, list, indexed, m, func(i int, t searchTurn) {
			row := &list[i]
			if relaxed && (row.titleMatch || row.Hits != 0 && !row.evidence.Relaxed) {
				return
			}
			if score, start := m.Match(t.body); score > 0 {
				t.partial = short && !m.TopicHit(score)
				// A longer word is already selective. Keep its title and
				// repetition evidence even if only a substring matched, but
				// do not reward extra copies in generated envelopes or tasks.
				if !short && m.PlainWord() {
					if generatedEnvelope(t.body) {
						row.noiseHits++
						score -= 250
					} else if t.child {
						row.noiseHits++
					}
				}
				copies.consider(list, i, t, score, start, mode)
			}
		})
	}
	if err := pass(m, false); err != nil {
		return nil, err
	}
	if m.Question() && q.Role == "" && weakResults(list) {
		if alt := m.Relaxed(); alt != nil {
			if err := pass(alt, true); err != nil {
				return nil, err
			}
		}
		if word := adjacentSeed(m); word != "" && weakResults(list) {
			seed, err := historymatch.New(word, true)
			if err != nil {
				return nil, err
			}
			if indexed {
				// Gather additional authorized parts only now. A title matching
				// the seed alone is never evidence for the original question.
				sq := q
				sq.Matcher = seed
				extra, err := indexedSummaries(ctx, tx, roots, sq, nil)
				if err != nil {
					return nil, err
				}
				seen := make(map[int64]bool, len(list))
				for i := range list {
					seen[list[i].part] = true
				}
				for _, row := range extra {
					if !seen[row.part] {
						row.rank, row.titleMatch = 0, false
						list = append(list, row)
					}
				}
			}
			if err := relatedTurns(ctx, tx, q, list, indexed, seed); err != nil {
				return nil, err
			}
		}
	}
	if copies != nil {
		if err := copies.fold(ctx, tx, list); err != nil {
			return nil, err
		}
	}
	var newest int64
	for i := range list {
		if list[i].Hits > 0 {
			if short {
				newest = max(newest, list[i].evidence.ts)
			} else {
				newest = max(newest, list[i].LastTS)
			}
		}
	}
	for i := range list {
		row := &list[i]
		if short {
			row.rank = shortRank(row, newest, m.TopicHit(row.rank))
		} else if row.Hits > 0 {
			if row.titleMatch {
				row.evidence.score += 50
			}
			row.rank = max(row.rank, row.evidence.score) + min(max(row.Hits-row.noiseHits-1, 0), 5)*3
			// Break close ties in favor of recent discussions, without letting
			// recency outweigh a stronger match or an exact quotation.
			if !m.Exact() && row.LastTS > 0 && row.evidence.score >= 1000 {
				row.rank += 32 / (1 + int((newest-row.LastTS)/86400))
			}
		}
	}
	return list, nil
}

// Favor a conversation about the topic over a long thread with many log
// hits. Keep a verbatim user turn strongest and cap repetition and age.
func shortRank(row *historySummary, newest int64, titleTopic bool) int {
	if row.Hits == 0 {
		return row.rank
	}
	h := row.evidence
	score := h.score
	if titleTopic {
		score += 62
		if row.rank >= 1200 {
			score += 40
		}
	}
	// Corroboration from both speakers is one vote, however many times the
	// assistant repeats a keyword. Distinct prompts count more than echoes.
	if row.userHits > 0 && row.answerHit {
		score += 12
	}
	score += 10 * max(0, row.userHits-1)
	if h.ts > 0 {
		score += 40 / (1 + int((newest-h.ts)/86400))
	}
	return max(1, max(row.rank, score))
}

func weakResults(list []historySummary) bool {
	n := 0
	for i := range list {
		if list[i].titleMatch || list[i].Hits > 0 && !list[i].evidence.child {
			n++
			if n >= 3 {
				return false
			}
		}
	}
	return true
}

func searchCandidates(ctx context.Context, tx *sql.Tx, q HistoryRequest, list []historySummary, indexed bool, m *historymatch.Matcher, visit func(int, searchTurn)) error {
	if len(list) == 0 {
		return nil
	}
	expr := historyExpression(m.Candidates())
	var rows *sql.Rows
	var err error
	var positions map[int64]int
	if indexed && expr != "" {
		positions = make(map[int64]int, len(list))
		ids := make([]int64, len(list))
		for i := range list {
			ids[i] = list[i].part
			positions[ids[i]] = i
		}
		keys, err2 := json.Marshal(ids)
		if err2 != nil {
			return err2
		}
		rows, err = tx.QueryContext(ctx, `SELECT t.part,m.id,m.ts,m.role,m.subagent,m.body
 FROM hist.grams g CROSS JOIN hist.turns t ON t.mid=g.rowid
 CROSS JOIN hist.parts p ON p.id=t.part
 CROSS JOIN main.native_messages m ON m.id=t.mid AND m.host=p.host AND m.root=p.root AND m.session=p.session
 WHERE grams MATCH ? AND t.part IN (SELECT value FROM json_each(?))
 AND (?=0 OR (m.ts<>0 AND m.ts>=? AND m.ts<?))
 AND m.session<>'' AND m.role IN ('user','assistant') AND m.status<>'withdrawn'
 AND `+historyProject+`=p.dir AND m.id NOT IN (`+hiddenNativeRows+`) AND (?='' OR m.role=?)`+q.promptClause("m."), expr, string(keys), q.dated(), q.FromTS, q.BeforeTS, q.Role, q.Role)
	} else {
		data, err2 := historyKeys(list)
		if err2 != nil {
			return err2
		}
		rows, err = tx.QueryContext(ctx, historyKeyTable+`
 SELECT k.ord,id,ts,role,subagent,body FROM keys k CROSS JOIN native_messages
 WHERE host=k.host_id AND root=k.grant_root AND session=k.session_id
 AND `+historyProject+`=k.project_dir AND `+historyVisible+` AND (?='' OR role=?)
 AND (?=0 OR (ts<>0 AND ts>=? AND ts<?))`+q.promptClause(""), data, q.Role, q.Role, q.dated(), q.FromTS, q.BeforeTS)
	}
	if err != nil {
		return err
	}
	defer rows.Close()
	var key int64
	var t searchTurn
	for rows.Next() {
		if err = rows.Scan(&key, &t.id, &t.ts, &t.role, &t.child, &t.body); err != nil {
			return err
		}
		i := int(key)
		if positions != nil {
			var ok bool
			if i, ok = positions[key]; !ok {
				return ErrHistoryUnavailable
			}
		}
		visit(i, t)
	}
	return rows.Err()
}

// Keep intra-session hits chronological. Expanded readings are separate from
// the search response and must still pass the reader's character budgets.
func matchingTurns(ctx context.Context, tx *sql.Tx, row historySummary, q HistoryRequest) ([]HistoryResult, int, error) {
	var prev, t searchTurn
	pairs := q.Matcher.Question() && q.Role == ""
	columns := "id,role,body"
	fields := []any{&t.id, &t.role, &t.body}
	if pairs {
		columns += ",ts,subagent,branch,owner,message_id,parent"
		fields = append(fields, &t.ts, &t.child, &t.branch, &t.owner, &t.message, &t.parent)
	}
	rows, err := tx.QueryContext(ctx, `SELECT `+columns+` FROM native_messages
 WHERE host=? AND root=? AND session=? AND `+historyProject+`=? AND `+historyVisible+` AND (?='' OR role=?)
 AND (?=0 OR (ts<>0 AND ts>=? AND ts<?))`+q.promptClause("")+` ORDER BY ts,id`,
		row.Host, row.root, row.Session, row.Project, q.Role, q.Role, q.dated(), q.FromTS, q.BeforeTS)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	r := HistoryResult{HistoryThread: row.HistoryThread, TitleMatch: row.titleMatch}
	var extra []HistoryExcerpt
	nExtra := 0
	limit := historyLimit(q.Limit)
	for rows.Next() {
		if err = rows.Scan(fields...); err != nil {
			return nil, 0, err
		}
		if score, at := q.Matcher.Match(t.body); score > 0 {
			// Keep counting after the page fills, but only format excerpts for
			// the requested window. A direct hit rules out all expansions.
			if r.Hits >= q.Offset && len(r.Matches) < limit {
				h := excerpt(q.Matcher, t.id, t.body, at)
				h.MatchRole = t.role
				r.Matches = append(r.Matches, h)
			}
			r.Hits++
		} else if r.Hits == 0 && pairs {
			visible := nExtra >= q.Offset && len(extra) < limit
			var altHit bool
			if alt := q.Matcher.Relaxed(); alt != nil {
				if v, at := alt.Match(t.body); v > 0 {
					if visible {
						h := excerpt(alt, t.id, t.body, at)
						h.MatchRole, h.Relaxed = t.role, true
						extra = append(extra, h)
					}
					nExtra++
					altHit = true
				}
			}
			if !altHit && prev.id != 0 {
				if h, ok := pairHit(q.Matcher, prev, t); ok {
					if visible {
						extra = append(extra, h)
					}
					nExtra++
				}
			}
		}
		prev = t
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	if r.Hits == 0 {
		r.Matches, r.Hits = extra, nExtra
	}
	return []HistoryResult{r}, r.Hits, nil
}
