package store

// Each slot has an independent grant. Only the preferred slot's current
// directory may replace a fallback conversation in the workbench or queue.
var nativeSlots = [...]struct{ primary, fallback string }{
	{"cursor", "cursor_ide"},
	{"qwen_work", "qwen_legacy"},
}

func counterpart(host string) (peer string, fallback bool) {
	for _, pair := range nativeSlots {
		switch host {
		case pair.primary:
			return pair.fallback, false
		case pair.fallback:
			return pair.primary, true
		}
	}
	return "", false
}

// Resolve the preferred copy before applying keywords, project filters and
// pagination. This also guards a stale selection if a new source comes online.
const noPreferredSession = `NOT EXISTS (
 SELECT 1 FROM native_messages preferred
 WHERE preferred.host=? AND preferred.root=? AND preferred.session=native_messages.session
 AND ` + historyVisible + ` AND preferred.body<>'')`

func nativeSelection(roots map[string]string, host string) (string, []any) {
	var clause string
	var args []any
	for _, pair := range nativeSlots {
		if host != "" && host != pair.fallback || roots[pair.fallback] == "" || roots[pair.primary] == "" {
			continue
		}
		clause += " AND (host<>? OR " + noPreferredSession + ")"
		args = append(args, pair.fallback, pair.primary, roots[pair.primary])
	}
	return clause, args
}

// historySelection can expand mirrors only for a user-requested read.
// Keep the complete live grant map: dropping a root to reveal a mirror would
// also drop the primary, or bypass checks when reopening another account.
// Dispatch always calls nativeSelection directly, including after a search.
func historySelection(roots map[string]string, host string, includeMirrors bool) (string, []any) {
	if includeMirrors {
		return "", nil
	}
	return nativeSelection(roots, host)
}

// Claims survive a switch of source, including revocation. Cursor's export
// may omit the IDE's bubble ID and timestamp. For such mirrors, compare
// the occurrence of a turn within its role, not just the text. A later
// repetition of the same question must remain eligible.
const noClaimedMirror = `NOT EXISTS (
 SELECT 1 FROM native_messages p INDEXED BY native_sessions
 WHERE p.host=? AND p.session=native_messages.session AND p.role=native_messages.role
 AND p.status IN ('queued','filtered')
 AND ((p.message_id<>'' AND p.message_id=native_messages.message_id AND p.branch=native_messages.branch)
 OR (p.body=native_messages.body AND
   (SELECT count(*) FROM native_messages i
    WHERE i.host=p.host AND i.root=p.root AND i.session=p.session AND i.role=p.role AND i.body=p.body AND i.id<p.id)
   =
   (SELECT count(*) FROM native_messages i
    WHERE i.host=native_messages.host AND i.root=native_messages.root AND i.session=native_messages.session
    AND i.role=native_messages.role AND i.body=native_messages.body AND i.id<native_messages.id))))`

func nativeDispatchScope(roots map[string]string) (string, []any) {
	scope, args := nativeScope(roots)
	selection, binds := nativeSelection(roots, "")
	scope += selection
	args = append(args, binds...)
	for _, pair := range nativeSlots {
		for _, host := range []string{pair.primary, pair.fallback} {
			if roots[host] != "" {
				peer, _ := counterpart(host)
				scope += " AND (host<>? OR status<>'pending' OR " + noClaimedMirror + ")"
				args = append(args, host, peer)
			}
		}
	}
	for _, filter := range compileMirrors(roots) {
		scope += filter.clause
		args = append(args, filter.args...)
	}
	return kiloDispatchScope(roots, scope, args)
}
