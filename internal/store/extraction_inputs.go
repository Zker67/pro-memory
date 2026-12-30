package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
	"unicode/utf8"

	"github.com/Zker67/pro-memory/internal/nativeclaim"
)

// Optional side tables, installed with the first linked fact, never on open.
// An input batch is stored once even when several facts use the same turns.
const extractionSchema = `CREATE TABLE IF NOT EXISTS extraction_turns (
 batch TEXT NOT NULL, message_id INTEGER NOT NULL, session TEXT NOT NULL,
 source_version TEXT NOT NULL, PRIMARY KEY(batch,message_id)
);
CREATE INDEX IF NOT EXISTS extraction_message ON extraction_turns(message_id,batch);
CREATE INDEX IF NOT EXISTS extraction_session ON extraction_turns(session,batch);
CREATE TABLE IF NOT EXISTS extraction_facts (
 fact_id TEXT PRIMARY KEY, project_key TEXT NOT NULL, batch TEXT NOT NULL,
 content_hash TEXT NOT NULL, cited_id INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS extraction_batch ON extraction_facts(batch,project_key);`

type extractionTurn struct {
	ID               int64
	Session, Version string
}

type citation struct {
	message int64
	offset  int
}

type ExtractionBatch struct {
	project, id string
	turns       []extractionTurn
	citations   map[string]citation
}

// ExtractionInputs validates the immutable material stamps collected before
// normalization. A legacy cursor alone, an edited turn, a forwarded message
// or an ambiguous quote cannot be attributed as a direct user citation.
func (s *Store) ExtractionInputs(ctx context.Context, project string, claims []nativeclaim.Row, shown map[string]bool) (*ExtractionBatch, error) {
	if project == "" || project == ScopeGlobal || len(claims) == 0 {
		return nil, nil
	}
	expected := map[int64]string{}
	var ids []int64
	for _, c := range claims {
		if c.ID > 0 && c.Digest != "" {
			expected[c.ID] = c.Digest
			ids = append(ids, c.ID)
		}
	}
	if len(ids) == 0 {
		return nil, nil
	}
	raw, err := json.Marshal(ids)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id,uid,host,root,session,cwd,role,body,subagent,files,revision,`+ownQuestion("")+`
 FROM native_messages WHERE id IN(SELECT value FROM json_each(?)) AND `+historyVisible+`
 AND cwd<>'' AND status<>'unassigned' ORDER BY id`, string(raw))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	b := &ExtractionBatch{project: project, citations: map[string]citation{}}
	for rows.Next() {
		var id, rev int64
		var uid, host, root, session, dir, role, body, files string
		var sub, own bool
		if err := rows.Scan(&id, &uid, &host, &root, &session, &dir, &role, &body, &sub, &files, &rev, &own); err != nil {
			return nil, err
		}
		var paths []string
		if err := json.Unmarshal([]byte(files), &paths); err != nil {
			return nil, err
		}
		if nativeclaim.Material(host, root, session, dir, role, body, sub, paths) != expected[id] {
			continue
		}
		b.turns = append(b.turns, extractionTurn{id, HistoryRef(host, root, session, dir), sharedDigest(uid, host, root, session, dir, rev, body)})
		if own {
			next := 0
			for line := range strings.SplitSeq(body, "\n") {
				start := next
				next += utf8.RuneCountInString(line) + 1
				q := strings.TrimSpace(line)
				if q == "" || !shown[q] {
					continue
				}
				if prev, seen := b.citations[q]; seen {
					// A repeated line within one turn still identifies
					// the message, but not which occurrence was cited.
					if prev.message != id {
						prev.message = 0
					}
					prev.offset = 0
					b.citations[q] = prev
				} else {
					prefix := line[:strings.Index(line, q)]
					b.citations[q] = citation{id, start + utf8.RuneCountInString(prefix)}
				}
			}
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// Never turn ambiguity into a direct citation merely because one
	// contributor was edited or withdrawn while the model was running.
	if len(b.turns) != len(expected) {
		b.citations = nil
	}
	b.id = sharedDigest(project, b.turns)
	return b, nil
}

// AddExtractedFact uses the ordinary deduplication and lifecycle logic.
func (s *Store) AddExtractedFact(batch *ExtractionBatch, quote string, f Fact) (Fact, error) {
	return s.addFact(f, batch, quote)
}

func (b *ExtractionBatch) link(tx *sql.Tx, f Fact, quote string) error {
	if _, err := tx.Exec(extractionSchema); err != nil {
		return err
	}
	var exists bool
	if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM extraction_turns WHERE batch=?)", b.id).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		raw, err := json.Marshal(b.turns)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT INTO extraction_turns(batch,message_id,session,source_version)
 SELECT ?,value->>'ID',value->>'Session',value->>'Version' FROM json_each(?)`, b.id, string(raw)); err != nil {
			return err
		}
	}
	ref := b.citations[quote]
	_, err := tx.Exec(`INSERT INTO extraction_facts(fact_id,project_key,batch,content_hash,cited_id)
 VALUES(?,?,?,?,?)`, f.ID, b.project, b.id, NormalizeContentHash(f.Content), ref.message)
	if err != nil || ref.offset == 0 {
		return err
	}
	// This sparse companion preserves existing layouts and never requires
	// migration or a write from a reader opening an older library.
	if _, err = tx.Exec(`CREATE TABLE IF NOT EXISTS extraction_offsets(
 fact_id TEXT PRIMARY KEY, char_offset INTEGER NOT NULL CHECK(char_offset>0))`); err != nil {
		return err
	}
	_, err = tx.Exec("INSERT INTO extraction_offsets(fact_id,char_offset) VALUES(?,?)", f.ID, ref.offset)
	return err
}
