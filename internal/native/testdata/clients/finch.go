package clients

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
)

func finch(root, project, question, answer string, at int64) error {
	type row = map[string]any
	dir := filepath.Join(root, "pi", "sessions", "--sample--")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	id := "sample-finch"
	path := filepath.Join(dir, strconv.FormatInt(at, 10)+"_"+id+".jsonl")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	enc := json.NewEncoder(f)
	err = enc.Encode(row{"kind": "header", "id": id, "cwd": project, "createdAt": at * 1000})
	if err == nil {
		err = enc.Encode([]row{
			{"kind": "entry", "type": "message", "id": "u", "timestamp": at * 1000, "message": row{"role": "user", "content": question}},
			{"kind": "entry", "type": "message", "id": "a", "parentId": "u", "timestamp": (at + 1) * 1000, "message": row{"role": "assistant", "content": []row{{"type": "text", "text": answer}}}},
			{"kind": "value", "namespace": "pi.branch.tip", "key": "main", "op": "set", "value": "a"},
		})
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	return closeErr
}
