package store

import "strings"

// SourceUserPreference marks a project preference backed by a literal user
// statement. Model summaries and imported facts cannot corroborate a habit.
const SourceUserPreference = "incremental_user_preference"

// HasIndependentPreference checks corroboration without exposing another
// project's text. Unknown owners and lookup errors fail closed.
func (s *Store) HasIndependentPreference(projectKey, content string) bool {
	projectKey = strings.TrimSpace(projectKey)
	content = strings.TrimSpace(content)
	if projectKey == "" || projectKey == ScopeGlobal || content == "" {
		return false
	}
	var found bool
	err := s.db.QueryRow(`
		SELECT EXISTS (
			SELECT 1 FROM projects cur
			JOIN projects other ON other.realm = cur.realm AND other.project_key <> cur.project_key
			JOIN facts f ON f.project_key = other.project_key
			WHERE cur.project_key = ?
			  AND cur.role = 'project' AND cur.status = 'active'
			  AND other.role = 'project' AND other.status = 'active'
			  AND trim(cur.root) <> '' AND trim(other.root) <> ''
			  AND rtrim(replace(trim(cur.root), '\', '/'), '/') <>
			      rtrim(replace(trim(other.root), '\', '/'), '/') COLLATE NOCASE
			  AND f.scope = 'project' AND f.status = 'active'
			  AND f.category = 'preference' AND f.source = ?
			  AND f.content_hash = ? AND trim(f.content) = ? COLLATE NOCASE
		)`, projectKey, SourceUserPreference, NormalizeContentHash(content), content).Scan(&found)
	return err == nil && found
}
