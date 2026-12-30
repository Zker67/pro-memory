package native

import (
	"testing"
)

func TestKiroV3OnlyDropsFirstSyntheticDuplicate(t *testing.T) {
	root := t.TempDir()
	dir := "sessions/ws/main"
	cliFixture(t, root, dir+"/session.json", `{"modelId":"example"}`)
	cliFixture(t, root, dir+"/messages.jsonl", `{"id":"call","payload":{"type":"sub_agent_start","subSessionId":"agent","prompt":"same request"}}
`)
	const body = `{"id":"first","payload":{"type":"user","content":"same request"}}
{"id":"again","payload":{"type":"user","content":"same request"}}
{"id":"begin","payload":{"type":"assistant","operationType":"Say","content":"first part"}}
{"id":"placeholder","payload":{"type":"assistant","operationType":"Reasoning","content":"... …"}}
{"id":"end","payload":{"type":"assistant","operationType":"Say","content":"second part"}}
`
	path := cliFixture(t, root, dir+"/sub-executions/agent.jsonl", body)
	meta := metadataSet{}
	var rows []Record
	_, err := parseKiroV3(meta.context(t.Context()), "kiro", path, root, Cursor{}, int64(len(body)), func(r Record) error { rows = append(rows, r); return nil })
	if err != nil || len(rows) != 3 || rows[0].ID != "dispatch:agent" || rows[1].ID != "again" || rows[2].ID != "begin" || rows[2].Text != "first part\n\nsecond part" {
		t.Fatalf("dispatch replay: %+v %v", rows, err)
	}
	if got := meta["agent"]; got.ParentSession != "main" || got.Relation != "subagent" {
		t.Fatalf("owner metadata %+v", got)
	}
}
