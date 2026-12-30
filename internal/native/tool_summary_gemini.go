package native

import (
	"context"
	"path/filepath"
)

type geminiTool struct {
	id, name string
	state    toolResult
}

// A rewind or patch may remove or replace an earlier successful call. Keep
// only the control fields and count the journal's final order once.
type geminiTools struct {
	messages map[string][]geminiTool
	seen     int
}

func (g *geminiTools) replace(id, role string, msg map[string]any) error {
	delete(g.messages, id)
	if role != "assistant" || msg["toolCalls"] == nil {
		return nil
	}
	calls, ok := msg["toolCalls"].([]any)
	if !ok || len(calls) > 16384-g.seen {
		return errExtraFormat
	}
	g.seen += len(calls)
	for _, raw := range calls {
		call, ok := raw.(map[string]any)
		if !ok {
			return errExtraFormat
		}
		g.messages[id] = append(g.messages[id], geminiTool{
			extraFirst(call, "id", "toolCallId"), extraFirst(call, "name"), toolOutcome(call["isError"], extraFirst(call, "status")),
		})
	}
	return nil
}

func (t *toolTally) geminiTools(ctx context.Context, session, project string, in ToolInput) error {
	path := filepath.Join(in.Root, in.RelativePath)
	if !filepath.IsLocal(in.RelativePath) || !matchExtra("gemini", path) || !within(in.Root, path) {
		return errGrant
	}
	g := geminiHistory{messages: make(map[string]Record), cwd: geminiCWD(in.Root, path), tools: &geminiTools{messages: make(map[string][]geminiTool)}}
	if err := g.decode(ctx, in, path); err != nil {
		return err
	}
	if g.session != session || g.cwd != project {
		return errGrant
	}
	for _, id := range g.order {
		for _, c := range g.tools.messages[id] {
			t.add(c.id, c.name)
			t.resolve(c.id, c.state)
		}
	}
	return ctx.Err()
}
