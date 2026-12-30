package store

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/project"
)

// NativeProjectBindings returns Claude's absolute transcript directory ->
// verified project root, without opening any client files. The caller
// supplies only active grants, primary first (empty if only extras are active).
// A directory name alone is never evidence: Claude's slug loses punctuation.
func (s *Store) NativeProjectBindings(ctx context.Context, roots []string) (map[string]string, error) {
	return s.nativeProjectBindings(ctx, roots, false)
}

// NativeProjectBindingsForDiscovery preserves a negative decision for every
// ambiguous origin. A client registry can supply missing evidence, but it
// must never override a contradiction already observed in authorized history.
func (s *Store) NativeProjectBindingsForDiscovery(ctx context.Context, roots []string) (map[string]string, error) {
	return s.nativeProjectBindings(ctx, roots, true)
}

func (s *Store) nativeProjectBindings(ctx context.Context, roots []string, includeConflicts bool) (map[string]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	out := map[string]string{}
	var slots []string
	var args []any
	for i, root := range roots {
		if !bindingPath(root) {
			continue
		}
		host := "claude"
		if i > 0 {
			host = config.SourceGrantID(host, root)
		}
		slots = append(slots, "(?,?)")
		args = append(args, host, filepath.Clean(root))
	}
	if len(slots) == 0 {
		return out, nil
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	// Pre-history and pre-provenance stores cannot prove a binding. A
	// reader must neither migrate them nor fall back to another account.
	var supported bool
	if err = tx.QueryRowContext(ctx, `SELECT count(*)=3 AND
		EXISTS(SELECT 1 FROM pragma_table_info('native_files') WHERE name='relative_path')
		AND EXISTS(SELECT 1 FROM pragma_table_info('native_origins') WHERE name='hidden')
		AND EXISTS(SELECT 1 FROM pragma_table_info('native_messages') WHERE name='subagent')
		FROM sqlite_schema WHERE type='table' AND name IN ('native_files','native_messages','native_origins')`).Scan(&supported); err != nil || !supported {
		return out, err
	}
	// Start at native_sessions(host,...) for each slot. Collapse repeated
	// turns before looking up file metadata. The origin itself must be visible
	// even when another copy of that message remains readable elsewhere.
	rows, err := tx.QueryContext(ctx, `WITH active(host,root) AS (VALUES `+strings.Join(slots, ",")+`),
		owners AS MATERIALIZED (
		 SELECT DISTINCT m.root,o.file_key,m.cwd
		 FROM active a CROSS JOIN native_messages m ON m.host=a.host AND m.root=a.root
		 CROSS JOIN native_origins o ON o.message_row=m.id AND o.hidden=0
		 WHERE m.session<>'' AND m.cwd<>'' AND m.role IN ('user','assistant') AND m.subagent=0
		  AND m.status IN ('history','pending','queued','filtered'))
		SELECT a.root,f.relative_path,a.cwd FROM owners a
		CROSS JOIN native_files f ON f.file_key=a.file_key
		WHERE f.failed=0 AND f.stamp NOT IN ('','partial') AND f.relative_path<>''`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	// Release the database snapshot before probing local directory metadata.
	folders := map[string]string{}
	dirs := map[string]map[string]struct{}{}
	for rows.Next() {
		var root, relative, cwd string
		if err := rows.Scan(&root, &relative, &cwd); err != nil {
			return nil, err
		}
		dir := claudeTranscriptDir(root, relative)
		if dir == "" {
			continue
		}
		key := project.RootID(dir)
		if dirs[key] == nil {
			folders[key] = dir
			dirs[key] = map[string]struct{}{}
		}
		dirs[key][cwd] = struct{}{}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	// Claude records changes of working directory within a single project.
	// Every observed directory must still resolve to the same root. Never
	// infer ownership by a common prefix, majority, or a missing directory.
	resolved := map[string]string{}
	for key, candidates := range dirs {
		var owner string
		for cwd := range candidates {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			root, known := resolved[cwd]
			if !known {
				root = bindingProjectRoot(cwd)
				resolved[cwd] = root
			}
			if root == "" || owner != "" && project.RootID(root) != project.RootID(owner) {
				owner = ""
				break
			}
			owner = root
		}
		if owner != "" || includeConflicts {
			out[folders[key]] = owner
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func bindingProjectRoot(cwd string) string {
	if !bindingPath(cwd) || strings.TrimSpace(cwd) != cwd {
		return ""
	}
	// Resolve accepts missing paths and files for other use cases. Here an
	// offline folder, a path alias, or an inaccessible Git marker cannot
	// safely attest to a project. Check metadata only, never file contents.
	cwd = filepath.Clean(cwd)
	volume := filepath.VolumeName(cwd)
	cur := volume + string(filepath.Separator)
	for _, part := range strings.Split(cwd[len(cur):], string(filepath.Separator)) {
		cur = filepath.Join(cur, part)
		info, err := os.Lstat(cur)
		if err != nil || !info.IsDir() || info.Mode()&(os.ModeSymlink|os.ModeIrregular) != 0 {
			return ""
		}
	}
	expected := cwd
	for dir := cwd; ; dir = filepath.Dir(dir) {
		info, err := os.Lstat(filepath.Join(dir, ".git"))
		if err == nil {
			if !info.IsDir() && !info.Mode().IsRegular() {
				return ""
			}
			expected = dir
			break
		}
		if !os.IsNotExist(err) {
			return ""
		}
		if filepath.Dir(dir) == dir {
			break
		}
	}
	root := project.Resolve(cwd).Root
	if !bindingPath(root) || project.RootID(root) != project.RootID(expected) {
		return ""
	}
	return root
}

func bindingPath(p string) bool {
	return len(p) <= 4096 && utf8.ValidString(p) && filepath.IsAbs(p) && !strings.HasPrefix(filepath.ToSlash(p), "//") &&
		filepath.Dir(filepath.Clean(p)) != filepath.Clean(p) && !strings.ContainsAny(p[len(filepath.VolumeName(p)):], ":") &&
		!strings.ContainsFunc(p, unicode.IsControl) && !strings.Contains(p, "[REDACTED]") &&
		!strings.Contains("/"+filepath.ToSlash(p)+"/", "/../")
}

func claudeTranscriptDir(root, relative string) string {
	rel := filepath.FromSlash(relative)
	if !filepath.IsLocal(rel) || filepath.Clean(rel) != rel || !strings.EqualFold(filepath.Ext(rel), ".jsonl") ||
		strings.Contains(rel, ":") || strings.HasPrefix(filepath.Base(rel), ".") {
		return ""
	}
	// All three supported grant shapes (client home, projects, and a
	// single project's transcript directory) converge on this parent.
	dir := filepath.Dir(filepath.Join(root, rel))
	projects := filepath.Dir(dir)
	if root != dir && root != projects && root != filepath.Dir(projects) {
		return ""
	}
	if !strings.EqualFold(filepath.Base(projects), "projects") || !bindingPath(dir) ||
		strings.HasPrefix(filepath.Base(dir), ".") {
		return ""
	}
	return dir
}
