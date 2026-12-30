package history

import (
	"errors"
	"strings"
	"testing"

	"github.com/Zker67/pro-memory/internal/config"
	"github.com/Zker67/pro-memory/internal/store"
)

func TestAccountReferencesAndLiveRevocation(t *testing.T) {
	for _, host := range []string{"claude", "antigravity"} {
		t.Run(host, func(t *testing.T) {
			ctx := t.Context()
			l := newLibrary(t, host)
			second := t.TempDir()
			l.cfg.Collector.ExtraRoots[host] = []string{second}
			l.save()
			l.add(host, "same", l.here, "first", 1, "common first")
			key := config.SourceGrantID(host, second)
			msg := store.NativeMessage{UID: "second", Host: key, Root: second, Session: "same", CWD: l.here, TS: 2, Role: "user", Status: "history", Body: "common second"}
			if n, _, err := l.s.CommitNative(ctx, store.NativeFile{Key: "second", RelativePath: "second", Stamp: "ok"}, []store.NativeMessage{msg}); err != nil || n != 1 {
				t.Fatal(n, err)
			}
			r := l.reader("project")
			filter := Filter{Agent: host}
			search := SearchInput{ListInput: ListInput{Filter: filter}, Query: "common"}
			found, err := r.Search(ctx, search)
			if err != nil || found.Total != 2 || len(found.Sessions) != 2 {
				t.Fatal(found, err)
			}
			if _, err := r.Show(ctx, ShowInput{Filter: filter, Session: "same"}); !errors.Is(err, errAmbiguous) {
				t.Fatal("ambiguous ID resolved", err)
			}
			refs := map[string]Hit{}
			for _, item := range found.Sessions {
				if item.Agent != host || strings.Contains(item.Reference, "@") || !strings.Contains(item.Reference, "/"+host+"/") {
					t.Fatal("exposed internal grant key", item)
				}
				page, err := r.Show(ctx, ShowInput{Filter: filter, Session: item.Ref})
				if err != nil || len(page.Messages) != 1 {
					t.Fatal(page, err)
				}
				refs[page.Messages[0].Body] = item
			}
			first, other := refs["common first"], refs["common second"]
			if first.Ref == "" || other.Ref == "" || first.Ref == other.Ref {
				t.Fatal(refs)
			}
			if _, err := r.Context(ctx, ContextInput{Filter: filter, Session: first.Ref, MessageID: other.MessageID}); !errors.Is(err, errMissing) {
				t.Fatal("context crossed grants", err)
			}
			delete(l.cfg.Collector.Roots, host)
			l.save()
			if _, err := r.Show(ctx, ShowInput{Session: first.Ref}); !errors.Is(err, errMissing) {
				t.Fatal("revoked primary still readable", err)
			}
			only, err := r.Search(ctx, search)
			if err != nil || only.Total != 1 || only.Sessions[0].Ref != other.Ref {
				t.Fatal("lost extra account on primary removal", only, err)
			}
			delete(l.cfg.Collector.ExtraRoots, host)
			l.save()
			if _, err := r.Show(ctx, ShowInput{Session: other.Ref}); !errors.Is(err, errMissing) {
				t.Fatal("revoked account still readable", err)
			}
			if _, err := r.Context(ctx, ContextInput{MessageID: other.MessageID}); !errors.Is(err, errMissing) {
				t.Fatal("revoked context still readable", err)
			}
		})
	}
}
