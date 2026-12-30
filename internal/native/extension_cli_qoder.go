package native

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
)

// Qoder rewinds are append-only. Project the selected branch only after
// seeing the final leaf. Keep invisible graph nodes but never their content.
type qoderTree struct {
	session, leaf, relocated, worktree      string
	customTitle, aiTitle, model, branchName string
	fileIdentity                            bool
	subagent, hasLeaf, linked               bool
	nodes                                   map[string]qoderNode
	order                                   []string
	bytes                                   int
}

type qoderNode struct {
	Record
	response, model, gitBranch string
}

func (t *qoderTree) add(row map[string]any, pos int64) error {
	role := transcriptString(row, "type")
	switch role {
	case "custom-title":
		t.customTitle = transcriptMeta(row, "customTitle")
		return nil
	case "ai-title":
		t.aiTitle = transcriptMeta(row, "aiTitle")
		return nil
	case "runtime-config":
		t.model = transcriptMeta(row, "model")
		if t.model == "" {
			t.model = metadataField(row, "model", "name")
		}
		return nil
	case "relocated":
		t.relocated = transcriptMeta(row, "relocatedCwd")
		return nil
	case "worktree-state":
		worktree, _ := row["worktreeSession"].(map[string]any)
		t.worktree = transcriptMeta(worktree, "worktreePath")
		t.branchName = transcriptMeta(worktree, "worktreeBranch")
		return nil
	case "active-leaf":
		t.hasLeaf = true
		t.leaf = transcriptMeta(row, "leafUuid")
		v, exists := row["leafUuid"]
		if !exists || v != nil && t.leaf == "" {
			return errors.New("invalid active branch")
		}
		return nil
	case "user", "assistant", "system", "attachment":
	default:
		return nil
	}
	if row["isSidechain"] == true && !t.subagent {
		return nil
	}
	if t.nodes == nil {
		t.nodes = map[string]qoderNode{}
	}
	if session := transcriptMeta(row, "sessionId"); session != "" && !t.fileIdentity {
		t.session = session
	}
	id := transcriptMeta(row, "uuid")
	if id == "" {
		id = "byte:" + strconv.FormatInt(pos, 10)
	}
	parent := extraFirst(row, "logicalParentUuid", "parentUuid")
	t.linked = t.linked || parent != ""
	n := qoderNode{Record: Record{ID: id, Role: role, Parent: parent, Timestamp: transcriptStamp(row["timestamp"]), CWD: transcriptMeta(row, "cwd"), Subagent: t.subagent}}
	msg, _ := row["message"].(map[string]any)
	origin, _ := row["origin"].(map[string]any)
	human := origin["kind"] == nil || origin["kind"] == "human" || origin["kind"] == "user"
	if (role == "assistant" || role == "user" && human) && !exportHidden(row) && !exportHidden(msg) && row["isVisibleInTranscriptOnly"] != true {
		n.Text = exportText(msg["content"])
	}
	if role == "assistant" {
		n.response = transcriptMeta(msg, "id")
		if n.Text != "" {
			n.model = transcriptMeta(msg, "model")
		}
	}
	if n.Text != "" {
		n.gitBranch = transcriptMeta(row, "gitBranch")
	}
	t.bytes += len(n.model) + len(n.gitBranch) + len(n.Text) + len(id) + len(parent) + len(n.CWD) + len(n.response)
	if t.bytes > 32<<20 || len(t.nodes) >= 100000 {
		return errCLISize
	}
	if _, found := t.nodes[id]; !found {
		t.order = append(t.order, id)
	}
	t.nodes[id] = n
	return nil
}

func (t *qoderTree) branch() ([]string, error) {
	if !t.hasLeaf && !t.linked {
		return t.order, nil
	}
	leaf := t.leaf
	if !t.hasLeaf && len(t.order) > 0 {
		leaf = t.order[len(t.order)-1]
	}
	var ids []string
	for leaf != "" {
		node, found := t.nodes[leaf]
		// The first event in a child log may refer to the dispatch
		// from the parent file. Never follow that reference on disk.
		if !found && t.subagent && len(ids) > 0 && ids[len(ids)-1] == t.order[0] {
			break
		}
		if !found || len(ids) >= len(t.nodes) {
			return nil, errors.New("unresolved conversation branch")
		}
		ids = append(ids, leaf)
		leaf = node.Parent
	}
	slices.Reverse(ids)
	return ids, nil
}

func (t *qoderTree) publish(ctx context.Context, emit func(Record) error) error {
	ids, err := t.branch()
	if err != nil {
		return err
	}
	// Fragments from one model response can be siblings in the tree.
	groups := map[string][]string{}
	for _, id := range t.order {
		n := t.nodes[id]
		if n.response != "" {
			groups[n.response] = append(groups[n.response], id)
		}
	}
	var records []Record
	var cwd, previous, recordedBranch string
	model := t.model
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return err
		}
		node := t.nodes[id]
		rec := node.Record
		if node.model != "" {
			model = node.model
		}
		if node.gitBranch != "" {
			recordedBranch = node.gitBranch
		}
		switch {
		case t.worktree != "":
			cwd = t.worktree
		case t.relocated != "":
			cwd = t.relocated
		case rec.CWD != "":
			cwd = rec.CWD
		}
		if node.response != "" {
			siblings := groups[node.response]
			if len(siblings) == 0 {
				continue
			}
			delete(groups, node.response)
			var parts []string
			for _, sibling := range siblings {
				if text := t.nodes[sibling].Text; text != "" {
					parts = append(parts, text)
				}
			}
			rec.ID = siblings[0]
			rec.Text = strings.Join(parts, "\n")
		}
		if rec.Text == "" {
			continue
		}
		if len(records) == 0 && rec.Role == "user" && (strings.HasPrefix(rec.Text, "Target file this round: ") || strings.HasPrefix(rec.Text, "# Input\nCommand: ")) {
			return nil
		}
		rec.CWD, rec.Session, rec.Parent = cwd, t.session, previous
		previous = rec.ID
		records = append(records, rec)
	}
	title := t.customTitle
	if cleanMetadataTitle(title) == "" {
		title = t.aiTitle
	}
	if t.branchName != "" {
		recordedBranch = t.branchName
	}
	recordMetadata(ctx, SessionMetadata{Session: t.session, Title: title, Model: model, GitBranch: recordedBranch})
	for _, rec := range records {
		if err := emit(rec); err != nil {
			return err
		}
	}
	return ctx.Err()
}
