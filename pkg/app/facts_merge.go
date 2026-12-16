package app

import "github.com/Zker67/pro-memory/internal/ops"

// MergeFacts folds near-duplicates into keepID: it takes content (a new version when the text changes;
// "" keeps its text) and supersedes the others, which stay in its lineage.
func (s *Service) MergeFacts(keepID, content string, others []string) (Fact, error) {
	return ops.MergeFacts(s.st, s.Config(), keepID, content, others)
}

// SplitFact replaces an over-long fact by parts: the first becomes its new version, the rest new facts
// of the same owner, category and tags.
func (s *Service) SplitFact(id string, parts []string) ([]Fact, error) {
	return ops.SplitFact(s.st, s.Config(), id, parts)
}
