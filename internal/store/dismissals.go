package store

import (
	"errors"
	"strings"
	"time"
)

// Dismissal is a hygiene finding the user chose to ignore. Until 0 means for good.
type Dismissal struct {
	Fingerprint string `json:"fingerprint"`
	Kind        string `json:"kind"`
	DismissedAt int64  `json:"dismissed_at"`
	Until       int64  `json:"until"`
}

// DismissFinding records (or renews) a dismissal of the finding fingerprint until the unix time until
// (0 = for good).
func (s *Store) DismissFinding(fingerprint, kind string, until int64) error {
	fingerprint, kind = strings.TrimSpace(fingerprint), strings.TrimSpace(kind)
	if fingerprint == "" || kind == "" {
		return errors.New("finding fingerprint and kind are required")
	}
	_, err := s.db.Exec(`
		INSERT INTO hygiene_dismissals(fingerprint, kind, dismissed_at, until) VALUES (?, ?, ?, ?)
		ON CONFLICT(fingerprint) DO UPDATE SET kind = excluded.kind, dismissed_at = excluded.dismissed_at, until = excluded.until`,
		fingerprint, kind, time.Now().Unix(), until)
	return err
}

// UndismissFinding drops a dismissal; the finding shows again on the next sweep.
func (s *Store) UndismissFinding(fingerprint string) error {
	_, err := s.db.Exec(`DELETE FROM hygiene_dismissals WHERE fingerprint = ?`, strings.TrimSpace(fingerprint))
	return err
}

// ActiveDismissals returns the fingerprints dismissed and not yet expired at now. It never writes;
// expired rows simply stop counting (a later dismissal of the same finding overwrites them).
func (s *Store) ActiveDismissals(now int64) (map[string]Dismissal, error) {
	rows, err := s.db.Query(`SELECT fingerprint, kind, dismissed_at, until FROM hygiene_dismissals WHERE until = 0 OR until > ?`, now)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]Dismissal{}
	for rows.Next() {
		var d Dismissal
		if err := rows.Scan(&d.Fingerprint, &d.Kind, &d.DismissedAt, &d.Until); err != nil {
			return nil, err
		}
		out[d.Fingerprint] = d
	}
	return out, rows.Err()
}
