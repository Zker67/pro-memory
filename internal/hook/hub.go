package hook

import (
	"fmt"
	"strings"

	"github.com/Zker67/pro-memory/internal/project"
	"github.com/Zker67/pro-memory/internal/recall"
	"github.com/Zker67/pro-memory/internal/store"
)

const (
	// Bounded per-mount budget so one targeted sub-project never bloats a single prompt turn.
	hubMountMaxLines = 12
	hubMountMaxBytes = 1536
	// At most this many sub-projects are mounted per session (and at most one per turn).
	hubMountMaxPerSession = 2
	// Session dedup marker stored alongside fact IDs in inject_state.injected_fact_ids (no schema change).
	mountedMarkerPrefix = "mounted:"
)

const hubMountHeaderNote = " The [Mounted Project Context] block holds the core notes of the sub-project this prompt targets (mounted once per session from the workspace hub) — apply it only to that sub-project's path and do NOT re-read its notes.md manually."

type hubMount struct {
	Record store.ProjectRecord
	Body   string
}

// lookupHub reports whether proj is a registered role=hub root; any lookup failure falls back to normal project behavior.
func lookupHub(st *store.Store, proj project.Identity) (store.ProjectRecord, bool) {
	if st == nil || proj.Key == "" || proj.Key == store.ScopeGlobal {
		return store.ProjectRecord{}, false
	}
	rec, err := st.GetProjectByKey(proj.Key)
	if err != nil || rec.Role != project.RoleHub {
		return store.ProjectRecord{}, false
	}
	return rec, true
}

// buildHubLightContext renders the hub SessionStart header: global profile plus a minimal hub block,
// without the hub's mixed notes.md or boot index. Output is byte-deterministic for Prompt Cache reuse.
func buildHubLightContext(globalMD, mode string, hub store.ProjectRecord) string {
	var hubBlock strings.Builder
	fmt.Fprintf(&hubBlock, "[Workspace Hub: %s]", hub.Name)
	if summary := strings.TrimSpace(hub.Summary); summary != "" {
		hubBlock.WriteString("\n" + summary)
	}
	hubBlock.WriteString("\nSub-project memory is not preloaded at this hub root; once a prompt names a specific sub-project, its core notes are mounted on demand as [Mounted Project Context: <name> | path=<root>].")

	var sections []string
	if globalMD != "" {
		sections = append(sections, "[Global Profile]\n"+globalMD)
	}
	sections = append(sections, hubBlock.String())
	return assembleStaticHeader(mode, sections, globalMD+"\n"+hubBlock.String())
}

// mountedSessionKeys returns project keys already mounted (or staged for mounting) in this session.
func mountedSessionKeys(injected map[string]bool) []string {
	var keys []string
	for id := range injected {
		if strings.HasPrefix(id, mountedMarkerPrefix) {
			keys = append(keys, strings.TrimPrefix(id, mountedMarkerPrefix))
		}
	}
	return keys
}

// mountedStaticCache returns the bounded notes already mounted in this session so later turns dedup against them.
func mountedStaticCache(homeDir string, st *store.Store, injected map[string]bool) string {
	var parts []string
	for _, key := range mountedSessionKeys(injected) {
		rec, err := st.GetProjectByKey(key)
		if err != nil {
			continue
		}
		if body := buildMountBody(homeDir, rec, nil); body != "" {
			parts = append(parts, body)
		}
	}
	return strings.Join(parts, "\n")
}

// selectHubMount picks at most one same-realm, active role=project target routed this turn that has not been
// mounted yet. Targets that produced recalled facts come first; weak (non-confident) routes need recalled facts.
func selectHubMount(homeDir string, hub store.ProjectRecord, res recall.Result, injected map[string]bool) (hubMount, bool) {
	if len(mountedSessionKeys(injected)) >= hubMountMaxPerSession || len(res.RoutedProjects) == 0 {
		return hubMount{}, false
	}
	withFacts := make(map[string]bool)
	for _, f := range res.Facts {
		if f.Scope == store.ScopeProject {
			withFacts[f.ProjectKey] = true
		}
	}
	var ordered []store.ProjectRecord
	for _, t := range res.RoutedProjects {
		if withFacts[t.Key] {
			ordered = append(ordered, t)
		}
	}
	if res.RouteConfident {
		for _, t := range res.RoutedProjects {
			if !withFacts[t.Key] {
				ordered = append(ordered, t)
			}
		}
	}
	for _, t := range ordered {
		if injected[mountedMarkerPrefix+t.Key] || !hubMountEligible(hub, t) {
			continue
		}
		if body := buildMountBody(homeDir, t, res.Facts); body != "" {
			return hubMount{Record: t, Body: body}, true
		}
	}
	return hubMount{}, false
}

// hubMountEligible enforces the realm hard boundary regardless of recall.enforce_realm: hubs only mount
// active writable sub-projects in their own realm, never reference repos or other hubs.
func hubMountEligible(hub, target store.ProjectRecord) bool {
	return target.Key != "" &&
		target.Key != hub.Key &&
		target.Role == project.RoleProject &&
		target.Status == project.StatusActive &&
		store.AllowsCrossProjectRealm(hub.Realm, target.Realm)
}

// buildMountBody returns the bounded bullet lines of target's notes.md, skipping headings/managed comments
// and any line that repeats a card already recalled this turn.
func buildMountBody(homeDir string, target store.ProjectRecord, recalled []store.Fact) string {
	notesPath, _ := store.ResolveProjectNotesPath(homeDir, target.Identity())
	md, _ := store.ReadMarkdown(notesPath)
	if md == "" {
		return ""
	}
	var sameProject []store.Fact
	for _, f := range recalled {
		if f.Scope == store.ScopeProject && f.ProjectKey == target.Key {
			sameProject = append(sameProject, f)
		}
	}
	var out []string
	size := 0
	for _, raw := range strings.Split(store.UniqueNoteBullets(md), "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "<!--") || repeatsRecalledCard(line, sameProject) {
			continue
		}
		if len(out) >= hubMountMaxLines || size+len(line)+1 > hubMountMaxBytes {
			break
		}
		out = append(out, line)
		size += len(line) + 1
	}
	return strings.Join(out, "\n")
}

// A shorter card cannot cover a note that adds a caveat or a conflicting value.
// Accept a complete leading sentence or an explicitly clipped prefix.
func repeatsRecalledCard(line string, recalled []store.Fact) bool {
	if len(recalled) == 0 {
		return false
	}
	core := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "-"))
	category := "fact"
	if strings.HasPrefix(core, "[") {
		if end := strings.Index(core, "]"); end > 0 {
			category = core[1:end]
			core = strings.TrimSpace(core[end+1:])
		}
	}
	clipped := strings.HasSuffix(core, "…") || strings.HasSuffix(core, "...")
	core = comparableBullet(strings.TrimSuffix(strings.TrimSuffix(core, "…"), "..."))
	if len([]rune(core)) < 8 {
		return false
	}
	for _, f := range recalled {
		if f.Category != "" && f.Category != category {
			continue
		}
		c := comparableBullet(f.Content)
		if c == core || strings.HasPrefix(c, core+"。") || strings.HasPrefix(c, core+". ") || (clipped && strings.HasPrefix(c, core)) {
			return true
		}
	}
	return false
}

func formatMountBlock(m hubMount) string {
	return fmt.Sprintf("[Mounted Project Context: %s | path=%s]\n%s", m.Record.Name, m.Record.Root, m.Body)
}
