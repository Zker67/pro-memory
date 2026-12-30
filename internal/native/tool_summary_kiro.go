package native

import "encoding/json"

// Only decode control fields. Kiro output, images and external file
// references never need to be materialized to count a result.
func (j *toolJournal) kiro(line []byte) bool {
	var row struct {
		SessionID, Cwd string
		Payload        struct {
			Type, ToolCallID, ToolName, Status, SubSessionID string
			Success                                          *bool
		}
	}
	if json.Unmarshal(line, &row) != nil {
		return false
	}
	if row.SessionID != "" && row.SessionID != j.session || row.Cwd != "" && row.Cwd != j.project {
		return true
	}
	j.matched = true
	p := row.Payload
	switch p.Type {
	case "tool_call":
		j.add(p.ToolCallID, p.ToolName)
		if p.Status == "denied" || p.Status == "failed" {
			j.resolve(p.ToolCallID, toolFailure)
		}
	case "tool_result":
		if p.Success != nil {
			j.resolve(p.ToolCallID, toolOutcome(!*p.Success, ""))
		}
	case "sub_agent_start", "sub_agent_complete":
		if p.SubSessionID == "" {
			return true
		}
		id := "agent:" + p.SubSessionID
		if p.Type == "sub_agent_start" {
			j.add(id, "subagent")
		} else {
			j.resolve(id, toolOutcome(nil, p.Status))
		}
	}
	return true
}

func (j *toolJournal) grok(line []byte) bool {
	var row struct {
		Params struct {
			SessionID string
			Update    struct{ SessionUpdate, ToolCallID, Title, Status string }
		}
	}
	if json.Unmarshal(line, &row) != nil {
		return false
	}
	if row.Params.SessionID != "" && row.Params.SessionID != j.session {
		return true
	}
	j.matched = true
	u := row.Params.Update
	if u.SessionUpdate == "tool_call" {
		j.add(u.ToolCallID, u.Title)
	}
	if u.SessionUpdate == "tool_call" || u.SessionUpdate == "tool_call_update" {
		j.resolve(u.ToolCallID, toolOutcome(nil, u.Status))
	}
	return true
}
