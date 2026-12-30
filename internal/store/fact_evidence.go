package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"github.com/Zker67/pro-memory/internal/config"
)

// FactEvidence is a local candidate, never authority to disclose the source.
// The caller must recheck project access and grant status via the original
// reader before returning the reference. No text or filesystem path travels
// with the fact, its exported version, the injection header or recall.
type FactEvidence struct {
	FactID        string `json:"fact_id"`
	Kind          string `json:"kind"` // history (direct), native (direct), batch (context only)
	Agent         string `json:"agent"`
	Session       string `json:"session,omitempty"`
	MessageID     int64  `json:"message_id,omitempty"`
	CharOffset    int    `json:"char_offset,omitempty"`
	NativeGrant   string `json:"native_grant,omitempty"`
	NativeRef     string `json:"native_ref,omitempty"`
	SourceVersion string `json:"-"`
	project       string
}

// FactEvidence takes either a fact ID or a message ID, never both.
func (s *Store) FactEvidence(ctx context.Context, projectKey, factID string, messageID int64, limit, offset int) ([]FactEvidence, error) {
	if (factID == "") == (messageID == 0) || messageID < 0 {
		return nil, errors.New("specify one fact or message")
	}
	return s.factEvidence(ctx, projectKey, factID, messageID, "", limit, offset)
}

// MessageFactEvidence verifies both coordinates before pagination so an
// unrelated session cannot reveal even the number of matching facts.
func (s *Store) MessageFactEvidence(ctx context.Context, projectKey, session string, messageID int64, limit, offset int) ([]FactEvidence, error) {
	if messageID <= 0 || !strings.HasPrefix(session, "h1_") || len(session) != 35 {
		return nil, ErrHistoryUnavailable
	}
	return s.factEvidence(ctx, projectKey, "", messageID, session, limit, offset)
}

// SessionFactEvidence returns at most one current citation per fact.
func (s *Store) SessionFactEvidence(ctx context.Context, projectKey, session string, limit, offset int) ([]FactEvidence, error) {
	if !strings.HasPrefix(session, "h1_") || len(session) != 35 {
		return nil, ErrHistoryUnavailable
	}
	return s.factEvidence(ctx, projectKey, "", 0, session, limit, offset)
}

// CheckHistoryEvidence closes the gap between the initial lookup and a
// separate authorized history read. A context excerpt may otherwise have
// been replaced in place by the time the caller has finished reading it.
func (s *Store) CheckHistoryEvidence(ctx context.Context, e FactEvidence) error {
	if (e.Kind != "batch" && e.Kind != "history") || e.FactID == "" || e.MessageID <= 0 || e.project == "" {
		return ErrHistoryUnavailable
	}
	rows, err := s.factEvidence(ctx, e.project, e.FactID, e.MessageID, e.Session, 1, 0)
	if err != nil {
		return err
	}
	if len(rows) != 1 || rows[0] != e {
		return ErrHistoryUnavailable
	}
	return nil
}

func (s *Store) factEvidence(ctx context.Context, projectKey, factID string, messageID int64, session string, limit, offset int) ([]FactEvidence, error) {
	if projectKey == "" || projectKey == ScopeGlobal {
		return nil, nil
	}
	if limit <= 0 {
		limit = 20
	}
	limit = min(limit, 100)
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var shared, batch, offsets bool
	if err = tx.QueryRowContext(ctx, `SELECT
 (SELECT count(*) FROM sqlite_schema WHERE type='table' AND name IN ('shared_proposals','shared_grants'))=2,
 EXISTS(SELECT 1 FROM sqlite_schema WHERE type='table' AND name='extraction_facts'),
 EXISTS(SELECT 1 FROM sqlite_schema WHERE type='table' AND name='extraction_offsets')`).Scan(&shared, &batch, &offsets); err != nil {
		return nil, err
	}
	if !shared && !batch {
		return nil, nil
	}
	var parts []string
	if shared {
		parts = append(parts, `SELECT p.fact_id,p.project_key,p.session,p.message_id,p.native_grant,p.native_ref,p.agent,p.source_version,
 CASE WHEN p.native_grant<>'' THEN 'native' ELSE 'history' END kind
 FROM shared_proposals p JOIN facts f ON f.id=p.fact_id AND f.content=p.content AND f.scope=p.scope
 WHERE p.status='accepted' AND p.source_version<>'' AND
 ((p.message_id>0 AND p.session<>'') OR (p.native_ref<>'' AND EXISTS(
 SELECT 1 FROM shared_grants g WHERE g.id=p.native_grant AND g.agent=p.agent AND g.project_key IN ('',p.project_key))))`)
	}
	if batch {
		parts = append(parts, `SELECT p.fact_id,p.project_key,t.session,t.message_id,'','','',t.source_version,
 CASE WHEN p.cited_id>0 THEN 'history' ELSE 'batch' END
 FROM extraction_facts p JOIN extraction_turns t ON t.batch=p.batch AND (p.cited_id=0 OR p.cited_id=t.message_id)
 JOIN facts f ON f.id=p.fact_id AND f.content_hash=p.content_hash`)
	}
	var filters []string
	args := []any{projectKey}
	if factID != "" {
		filters = append(filters, "x.fact_id=?")
		args = append(args, factID)
	}
	if session != "" {
		filters = append(filters, "x.session=?")
		args = append(args, session)
	}
	if messageID > 0 {
		filters = append(filters, "x.message_id=?")
		args = append(args, messageID)
	}
	charOffset := "0"
	if offsets {
		charOffset = "coalesce((SELECT char_offset FROM extraction_offsets WHERE fact_id=x.fact_id),0)"
	}
	// Filter by immutable IDs first. Source text is only used to verify
	// stamps, never to fill the result. The live reader enforces grants.
	query := `WITH links(fact_id,project_key,session,message_id,native_grant,native_ref,agent,source_version,kind) AS (` +
		strings.Join(parts, " UNION ALL ") + `)
 SELECT x.fact_id,x.kind,x.session,x.message_id,x.native_grant,x.native_ref,x.agent,x.source_version,` + charOffset + `
 FROM links x JOIN facts f ON f.id=x.fact_id
 WHERE x.project_key=? AND (f.scope='global' OR (f.scope='project' AND f.project_key=x.project_key))
 AND f.status='active' AND NOT (f.category='planned' AND f.expires_at>0 AND f.expires_at<=unixepoch())
 AND ` + strings.Join(filters, " AND ") + ` ORDER BY x.kind='batch',f.updated_at DESC,x.fact_id,x.message_id DESC`
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	// Resolve only selected rows, never sort entire transcript bodies in
	// the temporary index. A statement is shared across this bounded page.
	turn, err := tx.PrepareContext(ctx, `SELECT uid,host,root,session,`+historyProject+`,revision,body,`+ownQuestion("")+`
 FROM native_messages WHERE id=? AND `+historyVisible)
	if err != nil {
		return nil, err
	}
	defer turn.Close()
	seen := map[string]bool{}
	var result []FactEvidence
	for rows.Next() {
		e := FactEvidence{project: projectKey}
		if err := rows.Scan(&e.FactID, &e.Kind, &e.Session, &e.MessageID, &e.NativeGrant, &e.NativeRef, &e.Agent, &e.SourceVersion, &e.CharOffset); err != nil {
			return nil, err
		}
		if session != "" && seen[e.FactID] {
			continue
		}
		if e.Kind != "native" {
			var host, root, sid, dir, uid, body string
			var rev int64
			var own bool
			err := turn.QueryRowContext(ctx, e.MessageID).Scan(&uid, &host, &root, &sid, &dir, &rev, &body, &own)
			if errors.Is(err, sql.ErrNoRows) {
				continue
			}
			if err != nil {
				return nil, err
			}
			if e.Kind == "history" && !own || HistoryRef(host, root, sid, dir) != e.Session || sharedDigest(uid, host, root, sid, dir, rev, body) != e.SourceVersion {
				continue
			}
			e.Agent = config.SourceBase(host)
		}
		if session != "" {
			seen[e.FactID] = true
		}
		if offset > 0 {
			offset--
			continue
		}
		result = append(result, e)
		if len(result) == limit {
			break
		}
	}
	return result, rows.Err()
}
