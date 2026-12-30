package store

import "context"

// NativeConclusions follows citations in the originating project only. Even a
// global fact must not reveal a citation created in another workspace. The
// service must additionally verify the current grant and document version.
func (s *Store) NativeConclusions(ctx context.Context, projectKey, grant, ref, version string, limit, offset int) (FactPage, error) {
	if projectKey == "" || projectKey == ScopeGlobal || grant == "" || ref == "" || version == "" {
		return FactPage{}, ErrSharedUnavailable
	}
	var ready bool
	if err := s.db.QueryRowContext(ctx, `SELECT count(*)=2 FROM sqlite_schema
		WHERE type='table' AND name IN ('shared_proposals','shared_grants')`).Scan(&ready); err != nil || !ready {
		return FactPage{}, err
	}
	// Match both the citation and current fact contents. Replaced, expired,
	// pending or revoked entries cannot appear, even in the displayed count.
	var filter sqlFilter
	filter.add(`id IN (SELECT p.fact_id FROM shared_proposals p
		JOIN shared_grants g ON g.id=p.native_grant AND g.agent=p.agent AND g.project_key IN ('',p.project_key)
		JOIN facts current ON current.id=p.fact_id AND current.content=p.content AND current.scope=p.scope
		WHERE p.status='accepted' AND p.project_key=? AND p.native_grant=? AND p.native_ref=? AND p.source_version=?)`,
		projectKey, grant, ref, version)
	return s.queryFacts(ctx, FactQuery{Projects: []string{ScopeGlobal, projectKey}, EffectiveOnly: true, Limit: limit, Offset: offset}, filter)
}
