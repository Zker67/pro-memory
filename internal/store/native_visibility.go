package store

import (
	"context"
	"database/sql"
	"encoding/json"
)

// Start with the sparse index of retractions. The usual empty result must
// not force an origin lookup for every message on every search.
const hiddenNativeRows = `SELECT r.message_row FROM native_origins r WHERE r.hidden=1 AND NOT EXISTS
 (SELECT 1 FROM native_origins v WHERE v.message_row=r.message_row AND v.hidden=0)`

func reconcileVisibility(ctx context.Context, tx *sql.Tx, file, snapshot string) error {
	// Reconcile only at the end of a complete authoritative snapshot, never
	// on an incomplete read or while committing its intermediate chunks.
	if _, err := tx.ExecContext(ctx, `WITH visibility AS MATERIALIZED (
  SELECT o.message_row id,m.uid NOT IN (SELECT value FROM json_each(?)) gone
  FROM native_origins o CROSS JOIN native_messages m ON m.id=o.message_row WHERE o.file_key=?
 ) UPDATE native_origins AS o SET hidden=v.gone FROM visibility v
 WHERE o.file_key=? AND o.message_row=v.id AND o.hidden<>v.gone`, snapshot, file, file); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `UPDATE native_messages SET status='withdrawn',revision=revision+1
 WHERE id IN (SELECT h.message_row FROM native_origins h WHERE h.file_key=? AND h.hidden=1
 AND NOT EXISTS (SELECT 1 FROM native_origins o WHERE o.message_row=h.message_row AND o.hidden=0))
 AND status IN ('pending','unassigned')`, file)
	return err
}

func (s *Store) NativeRetracted(ids []int64) (bool, error) {
	if len(ids) == 0 {
		return false, nil
	}
	encoded, err := json.Marshal(ids)
	if err != nil {
		return false, err
	}
	var found bool
	err = s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM json_each(?) WHERE value IN (`+hiddenNativeRows+`))`, string(encoded)).Scan(&found)
	return found, err
}
