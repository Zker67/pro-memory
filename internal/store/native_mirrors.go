package store

import (
	"runtime"
	"strings"

	"github.com/Zker67/pro-memory/internal/config"
)

// A mirror is only a second extraction path. Its content and grant remain
// independent. Build the same eligibility test at selection and at commit.
type mirrorFilter struct {
	clause string
	args   []any
}

func accountFamily(host string) string {
	if host == "alma" {
		return "codex"
	}
	return config.SourceBase(host)
}

// Only a trusted ACP thread link can associate two products. Text alone
// is insufficient. Match the occurrence as well to preserve repeated turns.
const availableMirror = `EXISTS (SELECT 1 FROM native_messages WHERE id=p.id AND ` + nativeDispatchable + `)`

const acpOccurrence = `
 AND p.ts BETWEEN native_messages.ts-120 AND native_messages.ts+120
 AND p.role=native_messages.role AND p.body=native_messages.body
 AND (SELECT count(*) FROM native_messages x WHERE x.host=p.host AND x.root=p.root AND x.session=p.session
       AND x.role=p.role AND x.body=p.body AND x.id<p.id)=
     (SELECT count(*) FROM native_messages x WHERE x.host=native_messages.host AND x.root=native_messages.root
       AND x.session=native_messages.session AND x.role=native_messages.role AND x.body=native_messages.body AND x.id<native_messages.id)`

// Drive the two directions by different indexes. An OR across session
// and owner makes an Alma turn scan every Codex message in older stores.
const acpMirror = ` AND (host<>'codex' OR status<>'pending' OR owner NOT GLOB 'alma:?*' OR NOT EXISTS (
 SELECT 1 FROM native_messages p WHERE p.host='alma' AND p.session=substr(native_messages.owner,6)
 AND (p.status IN ('queued','filtered') OR (p.root=? AND ` + availableMirror + `))` + acpOccurrence + `))
 AND (host<>'alma' OR status<>'pending' OR NOT EXISTS (
 SELECT 1 FROM native_messages p WHERE p.host='codex' AND p.owner<>'' AND p.owner='alma:'||native_messages.session
 AND p.status IN ('queued','filtered')` + acpOccurrence + `))`

func compileMirrors(roots map[string]string) map[string]*mirrorFilter {
	out := make(map[string]*mirrorFilter)
	if roots["kiro"] != "" {
		out["kiro"] = &mirrorFilter{clause: kiroMirror}
	}
	if roots["factory"] != "" {
		out["factory"] = &mirrorFilter{clause: droidMirror}
	}
	if roots["alma"] != "" || roots["codex"] != "" {
		out["codex"] = &mirrorFilter{acpMirror, []any{roots["alma"]}}
	}
	for _, host := range []string{"claude", "antigravity"} {
		keys := config.GrantKeys(roots, host)
		if len(keys) == 0 {
			continue
		}
		out[host] = accountCopies(host, keys, roots)
	}
	return out
}

// Compare both histories in their original message order. Joining on
// matching message IDs alone would skip missing or conflicting predecessors.
// Within each pair min(body) is the shorter string if it is a prefix.
const continuousAccountHistory = `NOT EXISTS (
 SELECT 1 FROM (
    SELECT row_number() OVER (ORDER BY id) pos, message_id,ts,role,cwd,parent,branch,owner,subagent,body
    FROM native_messages a INDEXED BY native_sessions
    WHERE a.host=native_messages.host AND a.root=native_messages.root
      AND a.session=native_messages.session AND a.id<native_messages.id AND ` + historyVisible + `
    UNION ALL
    SELECT row_number() OVER (ORDER BY id) pos, message_id,ts,role,cwd,parent,branch,owner,subagent,body
    FROM native_messages b INDEXED BY native_sessions
    WHERE b.host=p.host AND b.root=p.root AND b.session=p.session AND b.id<p.id AND ` + historyVisible + `
 )
 GROUP BY pos HAVING count(*)<>2 OR min(message_id)='' OR min(message_id)<>max(message_id)
 OR min(ts)<>max(ts) OR min(role)<>max(role) OR min(cwd)<>max(cwd)
 OR min(parent)<>max(parent) OR min(branch)<>max(branch) OR min(owner)<>max(owner)
 OR min(subagent)<>max(subagent)
 OR (min(body)<>max(body) AND (min(body)='' OR instr(max(body),min(body))<>1)))`

// The same question can be present in both copies while only one has
// complete answers. Compare extensions of the same native turns first,
// then coverage, so an unrelated new tail cannot outrank fuller replies.
// Score each source against all active copies, not just one other account:
// pairwise preferences can form a cycle with three divergent histories.
// Include claimed rows to keep the ranking stable while staging a batch.
const preferredAccountCopy = `(
 SELECT c.host=p.host AND c.root=p.root
 FROM native_messages c INDEXED BY native_sessions
 LEFT JOIN native_messages d INDEXED BY native_sessions
 ON d.host IN (SELECT host FROM grants) AND (d.host,d.root) IN (SELECT host,root FROM grants)
 AND d.host<>c.host
 AND d.session=c.session AND d.ts=c.ts AND d.message_id=c.message_id AND d.role=c.role
 AND d.cwd=c.cwd AND d.owner=c.owner AND d.branch=c.branch AND d.subagent=c.subagent AND d.parent=c.parent
 AND c.message_id<>'' AND c.ts>0 AND d.body<>'' AND c.body<>d.body AND instr(c.body,d.body)=1
 AND d.status IN ('pending','queued','filtered') AND d.id NOT IN (` + hiddenNativeRows + `)
 AND NOT EXISTS (SELECT 1 FROM native_origins o JOIN native_files f ON f.file_key=o.file_key
  WHERE o.message_row=d.id AND (f.stamp='partial' OR (f.failed=1 AND f.stamp='')))
 WHERE c.host IN (p.host,native_messages.host) AND c.session=p.session
 AND ((c.host=p.host AND c.root=p.root) OR (c.host=native_messages.host AND c.root=native_messages.root))
 AND c.cwd=p.cwd AND c.owner=p.owner AND c.branch=p.branch AND c.subagent=p.subagent
 AND c.status IN ('pending','queued','filtered') AND c.id NOT IN (` + hiddenNativeRows + `)
 AND NOT EXISTS (SELECT 1 FROM native_origins o JOIN native_files f ON f.file_key=o.file_key
  WHERE o.message_row=c.id AND (f.stamp='partial' OR (f.failed=1 AND f.stamp='')))
 GROUP BY c.host,c.root
 ORDER BY sum(coalesce(length(c.body)-length(d.body),0)) DESC,count(DISTINCT c.id) DESC,c.host,c.root LIMIT 1)`

func sameAccountDirectory(left, right string) string {
	if runtime.GOOS == "windows" {
		return "replace(" + left + ".root,char(92),'/')=replace(" + right + ".root,char(92),'/') COLLATE NOCASE"
	}
	return left + ".root=" + right + ".root"
}

// A slot change preserves the native UID fields except for the grant key.
// In particular Antigravity can resolve a better workspace for an existing
// message. Only independent roots require a matching timestamp, workspace,
// attribution, text and uninterrupted history.
func accountCopies(host string, keys []string, roots map[string]string) *mirrorFilter {
	args := []any{host, host + "@*", host, host + "@*"}
	var grants, pending string
	if len(keys) > 1 {
		var values []string
		for _, k := range keys {
			values = append(values, "(?,?)")
			args = append(args, k, roots[k])
		}
		grants = ", grants(host,root) AS (VALUES " + strings.Join(values, ",") + ")"
		pending = ` OR
    (p.status='pending' AND (p.host,p.root) IN (SELECT host,root FROM grants)
     AND ` + availableMirror + `
     AND NOT EXISTS (
       SELECT 1 FROM native_messages prior INDEXED BY native_sessions
       WHERE prior.host IN (SELECT host FROM family) AND ` + sameAccountDirectory("prior", "p") + ` AND prior.session=p.session
       AND prior.message_id=p.message_id AND prior.role=p.role AND prior.branch=p.branch
       AND prior.status IN ('history','queued','filtered'))
     AND (length(p.body)>length(native_messages.body) OR (p.body=native_messages.body AND ` + preferredAccountCopy + `)))`
	}
	return &mirrorFilter{clause: ` AND ((host<>? AND host NOT GLOB ?) OR status!='pending' OR message_id='' OR NOT EXISTS (
 WITH family(host) AS (SELECT ? UNION SELECT DISTINCT host FROM native_messages WHERE host GLOB ?)` + grants + `
 SELECT 1 FROM native_messages p INDEXED BY native_sessions
 WHERE p.host IN (SELECT host FROM family) AND p.session=native_messages.session
 AND (p.root<>native_messages.root OR p.host<>native_messages.host) AND p.message_id=native_messages.message_id
 AND p.role=native_messages.role AND p.branch=native_messages.branch
 AND ((` + sameAccountDirectory("p", "native_messages") + ` AND p.status IN ('history','queued','filtered')) OR (
 native_messages.ts>0 AND p.ts=native_messages.ts AND p.cwd=native_messages.cwd
 AND p.parent=native_messages.parent AND p.owner=native_messages.owner AND p.subagent=native_messages.subagent
 AND (p.body=native_messages.body OR (native_messages.body<>'' AND instr(p.body,native_messages.body)=1)
     OR (p.status IN ('queued','filtered') AND p.body<>'' AND instr(native_messages.body,p.body)=1))
 AND (p.status IN ('queued','filtered')` + pending + `)
 AND ` + continuousAccountHistory + `))))`, args: args}
}
