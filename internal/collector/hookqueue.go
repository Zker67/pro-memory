package collector

import (
	"github.com/Zker67/pro-memory/internal/project"
	"github.com/Zker67/pro-memory/internal/store"
)

const HookQueueSourceName = "hook-queue"

// FetchFromHookQueue converts pending capture_queue entries into normalized messages.
func FetchFromHookQueue(st *store.Store, limit int) ([]Message, []int64, error) {
	return FetchFromHookQueueWithGrace(st, limit, 0)
}

// FetchFromHookQueueWithGrace converts mature pending capture_queue entries older than idleGraceSec
// into normalized messages, matching WakeAdapter's idle grace semantics.
func FetchFromHookQueueWithGrace(st *store.Store, limit int, idleGraceSec int) ([]Message, []int64, error) {
	return FetchHookCaptures(st, limit, idleGraceSec, nil)
}

// FetchHookCaptures acknowledges filtered rows without merging them into later user turns.
func FetchHookCaptures(st *store.Store, limit int, idleGraceSec int, scheduled ScheduledPrompts) ([]Message, []int64, error) {
	events, err := st.PopPendingCapturesWithGrace(limit, idleGraceSec)
	if err != nil {
		return nil, nil, err
	}
	var msgs []Message
	var ids []int64
	for _, ev := range events {
		ids = append(ids, ev.ID)
		if project.IsEphemeralPath(ev.ProjectRoot) {
			continue
		}
		clean, ok := PrepareForConsolidation(ev.Role, ev.Text)
		if !ok || scheduled.Matches(ev.SessionID, ev.Role, clean) {
			continue
		}
		proj := project.Identity{
			Key:  ev.ProjectKey,
			Name: ev.ProjectName,
			Root: ev.ProjectRoot,
		}
		if proj.Key == "" {
			proj = project.Resolve(ev.ProjectRoot)
		}
		msgs = append(msgs, Message{
			Source:     HookQueueSourceName,
			CursorID:   ev.ID,
			SessionKey: ev.SessionID,
			AgentID:    ev.Host,
			Project:    proj,
			Role:       ev.Role,
			Text:       clean,
			Timestamp:  ev.CreatedAt,
		})
	}
	return FinalizeMessages(msgs), ids, nil
}
