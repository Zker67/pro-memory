package store

import "strings"

// Kilo can migrate the old editor task into its newer SQLite database.
// Keep both original histories. Suppress only the same migrated turn,
// pairing repeated text with its occurrence within a timestamp. The
// native_sessions index narrows each lookup to one second of one task.
const kiloPeer = `
 p.host=CASE native_messages.host WHEN 'kilocode' THEN 'kilo' ELSE 'kilocode' END
 AND p.session=native_messages.session AND p.ts=native_messages.ts
 AND p.role=native_messages.role AND p.body=native_messages.body
 AND (SELECT count(*) FROM native_messages i
      WHERE i.host=p.host AND i.root=p.root AND i.session=p.session AND i.ts=p.ts
      AND i.role=p.role AND i.body=p.body AND i.id<p.id)
   = (SELECT count(*) FROM native_messages i
      WHERE i.host=native_messages.host AND i.root=native_messages.root
      AND i.session=native_messages.session AND i.ts=native_messages.ts
      AND i.role=native_messages.role AND i.body=native_messages.body AND i.id<native_messages.id)`

// Pending copies compete only across active grants. Existing claims are
// durable even after revocation. They only participate in an existence
// check and never become payloads, queue entries, or visible history here.
func kiloDispatchScope(roots map[string]string, scope string, args []any) (string, []any) {
	if roots["kilo"] == "" && roots["kilocode"] == "" {
		return scope, args
	}
	return scope + ` AND (host NOT IN ('kilo','kilocode') OR status!='pending'
 OR session NOT GLOB 'ses_migrated_*' OR ts<=0 OR NOT EXISTS (
 SELECT 1 FROM native_messages p WHERE ` + kiloPeer + `
 AND (p.status IN ('queued','filtered') OR (p.host='kilo' AND p.root=? AND p.status='pending'))))`, append(args, roots["kilo"])
}

func kiloMigration(m NativeMessage) bool {
	return (m.Host == "kilocode" || m.Host == "kilo") && m.TS > 0 && strings.HasPrefix(m.Session, "ses_migrated_")
}
