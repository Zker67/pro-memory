package ops

import (
	"errors"
	"fmt"
	"strings"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/project"
	"github.com/Zker67/pro-memory/internal/store"
)

// MergeFacts folds near-duplicate facts into one: keepID gets content (as a new version, when the text
// changes) and every other id is superseded by it, so each original stays in the lineage. The owners'
// notes are refreshed once.
func MergeFacts(st *store.Store, cfg config.Config, keepID, content string, others []string) (store.Fact, error) {
	keep, err := st.GetFact(keepID)
	if err != nil {
		return store.Fact{}, err
	}
	if keep.Status != store.StatusActive {
		return store.Fact{}, fmt.Errorf("%w: %s", store.ErrFactNotActive, keepID)
	}
	var gone []store.Fact
	seen := map[string]bool{keepID: true}
	for _, id := range others {
		if seen[id] {
			continue
		}
		seen[id] = true
		f, err := st.GetFact(id)
		if err != nil {
			return store.Fact{}, err
		}
		if f.Status != store.StatusActive {
			return store.Fact{}, fmt.Errorf("%w: %s", store.ErrFactNotActive, id)
		}
		if f.Scope != keep.Scope || f.ProjectKey != keep.ProjectKey {
			return store.Fact{}, errors.New("merge requires facts from the same scope and project")
		}
		gone = append(gone, f)
	}
	if len(gone) == 0 {
		return store.Fact{}, errors.New("nothing to merge")
	}
	c := strings.TrimSpace(content)
	// When the merged text is one of the others' word for word, keep that one instead of editing.
	for i, f := range gone {
		if c != "" && strings.TrimSpace(f.Content) == c {
			gone[i], keep = keep, f
			break
		}
	}
	result := keep
	if c != "" && c != strings.TrimSpace(keep.Content) {
		res, err := EditFact(st, cfg, keep.ID, store.FactPatch{Content: &c}, false)
		if err != nil {
			return store.Fact{}, err
		}
		result = res.Fact
	}
	for _, f := range gone {
		if err := st.SupersedeFact(f.ID, result.ID); err != nil {
			return result, err
		}
	}
	return result, RefreshFactChanges(st, cfg, gone, []store.Fact{result})
}

// SplitFact replaces an over-long fact by several: the first part becomes its new version (keeping
// its counters), the rest are new facts of the same owner, category and tags.
func SplitFact(st *store.Store, cfg config.Config, id string, parts []string) ([]store.Fact, error) {
	var clean []string
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			clean = append(clean, p)
		}
	}
	if len(clean) == 0 {
		return nil, errors.New("no parts")
	}
	orig, err := st.GetFact(id)
	if err != nil {
		return nil, err
	}
	first, err := EditFact(st, cfg, id, store.FactPatch{Content: &clean[0]}, false)
	if err != nil {
		return nil, err
	}
	out := []store.Fact{first.Fact}
	var proj project.Identity
	if orig.Scope == store.ScopeProject && orig.ProjectKey != "" {
		rec, err := st.GetProjectByKey(orig.ProjectKey)
		if err != nil {
			return out, err
		}
		proj = rec.Identity()
	}
	for _, part := range clean[1:] {
		f, err := AddFact(st, cfg, proj, orig.Category, orig.Tags, part)
		if err != nil {
			return out, err
		}
		out = append(out, f)
	}
	return out, nil
}
