package native

import (
	"bufio"
	"context"
	"encoding/base32"
	"encoding/json"
	"io"
	"strings"
)

// Grok Bot's sand-client-persistence is a rolling cache. Only transcript
// replicas contain turns. Don't treat a last-message roster preview as one.
func grokSession(name string) string {
	raw, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(strings.ToUpper(strings.TrimSuffix(name, ".blob")))
	if err != nil {
		return ""
	}
	return grokReplicaKey(string(raw))
}

func grokReplicaKey(k string) string {
	rest, ok := strings.CutPrefix(k, "sand.client.slice.account.")
	user, session, found := strings.Cut(rest, ".transcript.replicas.")
	if !ok || !found || user == "" || session == "" || strings.ContainsAny(user+session, ".\r\n\x00") {
		return ""
	}
	// The cache key embeds an account identifier. Keep just an opaque local
	// identity so separate accounts never get merged or exposed in the UI.
	return "cache:" + key(user, session)
}

func grokReplicaInput(name string, r io.Reader) (string, io.Reader, error) {
	session := grokSession(name)
	if strings.HasSuffix(name, ".kblob") {
		// Long cache keys have an opaque filename and a JSON string header.
		br := bufio.NewReaderSize(r, 8192)
		line, err := br.ReadSlice('\n')
		var k string
		if err != nil || json.Unmarshal(line, &k) != nil {
			return "", nil, errExportFormat
		}
		session = grokReplicaKey(k)
		r = br
	}
	return session, r, nil
}

func grokVisible(row map[string]any) bool {
	return !exportHidden(row) && row["fromAgent"] == nil && row["toAgent"] == nil && row["fromUser"] == nil
}

func parseGrokReplica(ctx context.Context, name string, r io.Reader, emit func(Record) error) error {
	session, r, err := grokReplicaInput(name, r)
	if err != nil {
		return err
	}
	if session == "" {
		return nil
	}
	var doc struct {
		SchemaVersion int
		Value         struct{ Entries []map[string]any }
	}
	d := json.NewDecoder(r)
	if d.Decode(&doc) != nil || d.Decode(new(any)) != io.EOF || doc.SchemaVersion != 1 || doc.Value.Entries == nil {
		return errExportFormat
	}
	for _, row := range doc.Value.Entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !grokVisible(row) {
			continue
		}
		rec := Record{Session: session, ID: transcriptMeta(row, "id"), Timestamp: transcriptStamp(row["timestampMs"])}
		switch row["kind"] {
		case "message":
			rec.Role = transcriptMeta(row, "role")
			if rec.Role != "user" && rec.Role != "assistant" {
				continue
			}
			rec.Text = exportText(row["content"])
		case "send-message":
			msg, _ := row["message"].(map[string]any)
			if msg["type"] != "text" || exportHidden(msg) {
				continue
			}
			rec.Role, rec.Text = "assistant", exportText(msg["content"])
		default:
			continue
		}
		if rec.Text == "" {
			continue
		}
		// Position in a rolling cache is not a stable message identity.
		if rec.ID == "" {
			seq, ok := row["seq"].(float64)
			if !ok || seq <= 0 {
				return errExportFormat
			}
			rec.ID = extraSnapshotID(row, int(seq), "")
		}
		if err := emit(rec); err != nil {
			return err
		}
	}
	return nil
}
