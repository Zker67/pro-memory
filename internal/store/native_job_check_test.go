package store

import (
	"testing"

	"github.com/Zker67/pro-memory/internal/nativeclaim"
)

func TestNativeJobChecksBatchesIndependently(t *testing.T) {
	st := openNativeTestStore(t, t.TempDir())
	_, err := st.db.Exec(`INSERT INTO native_messages(id,uid,host,root,session,ts,cwd,role,body,status,revision,files)
    VALUES(1,'a','alma','root','thread',123,'project','user','original','queued',2,'[]'),
          (2,'b','alma','root','thread',123,'project','user','edited','queued',2,'[]'),
          (3,'c','alma','root','thread',123,'project','user','original','queued',2,'["new.go"]'),
          (4,'d','alma','root','thread',123,'project','user','original','withdrawn',1,'[]')`)
	if err != nil {
		t.Fatal(err)
	}
	source := func(id int64) nativeclaim.Row {
		return nativeclaim.Row{ID: id, Revision: 1, Digest: nativeclaim.Material("alma", "root", "thread", "project", "user", "original", false, nil)}
	}
	groups := [][]nativeclaim.Row{
		{source(1)}, // timestamp-only metadata revision
		{source(1), source(2)},
		{source(3)},
		{source(4)},
		{source(99)}, // a versioned source has disappeared
		{{ID: 99}},   // old clients have only a display cursor
		nil,          // non-native job
	}
	changed, err := st.changedNativeJobs(groups)
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range []bool{false, true, true, true, true, false, false} {
		if changed[i] != want {
			t.Fatalf("job %d changed=%v, want %v", i, changed[i], want)
		}
	}
}
