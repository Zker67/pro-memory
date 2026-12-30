package native

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
)

// Resolve one conversation only. A CLI index can additionally describe
// the desktop and IDE under the combined .gemini grant.
func editorAGProject(ctx context.Context, root, app, id string) (antigravityProject, bool, error) {
	combined := strings.EqualFold(filepath.Base(root), ".gemini")
	if app == "" || id == "" {
		return antigravityProject{}, false, nil
	}
	names := []string{app}
	if combined && app != "antigravity-cli" {
		names = append(names, "antigravity-cli")
	}
	target := antigravityID{app, id}
	found := map[antigravityID]antigravityProject{}
	for _, name := range names {
		dir := root
		if combined {
			dir = filepath.Join(root, name)
		}
		rows, err := readAntigravityIndexFor(ctx, dir, name, combined, id)
		if err != nil {
			return antigravityProject{}, false, err
		}
		if p, ok := rows[target]; ok {
			mergeAntigravityProject(found, target, p)
		}
	}
	p, ok := found[target]
	return p, ok, nil
}

func (t *toolTally) antigravityTools(ctx context.Context, session, project string, in ToolInput) error {
	path := filepath.Join(in.Root, in.RelativePath)
	if !matchExtra("antigravity", path) {
		return errGrant
	}
	app, id := antigravityScope(in.Root, path)
	combined := strings.EqualFold(filepath.Base(in.Root), ".gemini")
	if id == "" {
		if combined {
			return errGrant
		}
		dir := filepath.Dir(path)
		if filepath.Base(dir) == "logs" && filepath.Base(filepath.Dir(dir)) == ".system_generated" {
			dir = filepath.Dir(filepath.Dir(dir))
		}
		id = filepath.Base(dir)
	}
	p, found, err := editorAGProject(ctx, in.Root, app, id)
	_, _, metadata := splitStamp(in.Stamp)
	if err != nil || !found && metadata != "" || found && (p.subagent || p.cwd != project || !strings.HasSuffix(in.Stamp, "|"+key(p.cwd, "false"))) {
		return errGrant
	}
	st := transcriptState{Session: id}
	if found {
		st.CWD = p.cwd
	}
	expected := id
	first := true
	matched := false
	var pending []string
	ok := scanToolLines(ctx, in, false, func(seq int, line []byte) bool {
		var row map[string]any
		if json.Unmarshal(line, &row) != nil || row == nil {
			return false
		}
		st.Sequence = int64(seq)
		r := extraRecord("antigravity", row, &st)
		if st.Session != id || st.Subagent || st.CWD != "" && canonical(st.CWD) != canonical(project) {
			return false
		}
		if first && r.Text != "" {
			first = false
			if combined {
				if r.ID == "" {
					r.ID = transcriptFallbackID(st.Sequence, row, transcriptKey(r.Role, r.Text))
				}
				expected = id + "#" + key(r.Role, r.ID, strconv.FormatInt(r.Timestamp, 10), r.Text)[:24]
			}
			if expected != session {
				return false
			}
		}
		if st.CWD == "" && !found {
			return true
		}
		if !first {
			matched = true
		}
		kind := transcriptString(row, "type")
		switch kind {
		case "USER_INPUT", "CHECKPOINT":
			pending = nil
		case "PLANNER_RESPONSE":
			if r.Role != "assistant" || exportHidden(row) {
				return true
			}
			calls, _ := row["tool_calls"].([]any)
			step := r.ID
			if step == "" {
				step = "line:" + strconv.Itoa(seq)
			}
			for i, raw := range calls {
				c, _ := raw.(map[string]any)
				call := fmt.Sprintf("%s:%d", step, i)
				if _, exists := t.calls[call]; exists {
					continue
				}
				name := transcriptString(c, "name")
				switch strings.ToLower(name) {
				case "read_url_content":
					name = "read_url"
				case "browser_subagent":
					name = "subagent"
				case "replace_file_content", "multi_replace_file_content":
					name = "edit"
				}
				t.add(call, name)
				if len(pending) >= 16384 {
					return false
				}
				pending = append(pending, call)
			}
		case "VIEW_FILE", "RUN_COMMAND", "GREP_SEARCH", "LIST_DIRECTORY", "CODE_ACTION", "BROWSER_SUBAGENT", "SEARCH_WEB", "READ_URL_CONTENT", "ASK_QUESTION", "GENERIC", "ERROR_MESSAGE":
			if len(pending) == 0 {
				return true
			}
			call := pending[0]
			pending = pending[1:]
			status := strings.ToLower(transcriptString(row, "status"))
			if kind == "ERROR_MESSAGE" {
				status = "error"
			}
			t.resolve(call, toolOutcome(nil, status))
		}
		return true
	})
	if !ok || !matched {
		return errGrant
	}
	after, available, err := editorAGProject(ctx, in.Root, app, id)
	if err != nil || found != available || after != p {
		return errChanged
	}
	return nil
}
