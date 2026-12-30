package nativememory

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

// Keep the marker near the beginning and the body length exact. A file name,
// slug or generated timestamp alone must never satisfy the body search.
func budgetDocument(n int) string {
	const prefix = "marker keyword.\n"
	return prefix + strings.Repeat("padding.\n", (n-len(prefix))/9) + strings.Repeat(" ", (n-len(prefix))%9)
}

func TestThreadBodyLimitCanContinue(t *testing.T) {
	g, db := databaseFixture(t)
	if _, err := db.Exec("DELETE FROM stage1_outputs"); err != nil {
		t.Fatal(err)
	}
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	data := budgetDocument(1 << 20)
	for i := 16; i >= 0; i-- {
		if _, err := tx.Exec("INSERT INTO stage1_outputs VALUES(?, ?, NULL, ?, ?)", fmt.Sprintf("thread-%02d", i), fmt.Sprintf("entry %02d", i), data, i); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	metadata, err := Scan(t.Context(), g, "")
	if err != nil || metadata.Total != 17 || metadata.Skipped != 0 || metadata.NextScanOffset != 0 {
		t.Fatalf("inventory lost rows: n=%d skipped=%d scan=%d %v", metadata.Total, metadata.Skipped, metadata.NextScanOffset, err)
	}
	first, err := Scan(t.Context(), g, "keyword")
	if err != nil || first.Total != 16 || first.Skipped != 1 || first.NextScanOffset != 16 || len(first.Items) != 16 {
		t.Fatalf("lost first matches: n=%d skipped=%d scan=%d %v", first.Total, first.Skipped, first.NextScanOffset, err)
	}
	last, err := List(t.Context(), g, Query{Query: "keyword", ScanOffset: first.NextScanOffset})
	if err != nil || last.Total != 1 || last.Skipped != 0 || last.NextScanOffset != 0 || last.Items[0].Title != "entry 16" || !strings.Contains(last.Items[0].Snippet, "keyword") {
		t.Fatal("failed to resume thread body scan", last, err)
	}
	for _, hit := range first.Items {
		if hit.Ref == last.Items[0].Ref {
			t.Fatal("duplicate match across batches")
		}
	}
	got, err := Read(t.Context(), g, last.Items[0].Ref, 0, 14)
	if err != nil || got.Body != "marker keyword" {
		t.Fatal(got, err)
	}
}

func TestThreadInventoryCanContinueAndReadPastEntryLimit(t *testing.T) {
	g, db := databaseFixture(t)
	if _, err := db.Exec("DELETE FROM stage1_outputs"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`WITH RECURSIVE n(i) AS (
		SELECT ? UNION ALL SELECT i-1 FROM n WHERE i>0
	) INSERT INTO stage1_outputs SELECT printf('tid-%05d',i),printf('item %05d',i),NULL,
		printf('document %d',i),i FROM n`, maxEntries); err != nil {
		t.Fatal(err)
	}
	first, err := List(t.Context(), g, Query{Limit: 2})
	if err != nil || first.Total != maxEntries || first.NextOffset != 2 || first.NextScanOffset != maxEntries || first.Skipped != 1 {
		t.Fatal(first, err)
	}
	last, err := List(t.Context(), g, Query{Limit: 2, ScanOffset: first.NextScanOffset})
	if err != nil || last.Total != 1 || last.NextScanOffset != 0 || last.NextOffset != 0 || last.Skipped != 0 {
		t.Fatal(last, err)
	}
	detail, err := Read(t.Context(), g, last.Items[0].Ref, 0, 100)
	if err != nil || detail.Body != fmt.Sprintf("document %d", maxEntries) {
		t.Fatal(detail, err)
	}
	miss, err := List(t.Context(), g, Query{Query: "document 8192"})
	if err != nil || miss.Total != 0 || miss.NextScanOffset != maxEntries || miss.Skipped != 1 {
		t.Fatal(miss, err)
	}
	hit, err := List(t.Context(), g, Query{Query: "document 8192", ScanOffset: miss.NextScanOffset})
	if err != nil || hit.Total != 1 || hit.Items[0].Ref != detail.Ref {
		t.Fatal(hit, err)
	}
}

func TestFolderBodyLimitCanContinue(t *testing.T) {
	root := t.TempDir()
	data := budgetDocument(2 << 20)
	for i := 8; i >= 0; i-- {
		writeFixture(t, root, fmt.Sprintf("collection/%02d.md", i), data)
	}
	writeFixture(t, root, "collection/00.txt", "ignored")
	writeFixture(t, root, "collection/07/nested.md", "ignored")
	g := Grant{ID: "docs", Agent: "opencode", Path: filepath.Join(root, "collection")}
	first, err := List(t.Context(), g, Query{Query: "keyword", Limit: 1})
	if err != nil || first.Total != 8 || first.NextOffset != 1 || first.NextScanOffset != 8 || first.Skipped != 1 {
		t.Fatal(first, err)
	}
	last, err := List(t.Context(), g, Query{Query: "keyword", ScanOffset: first.NextScanOffset})
	if err != nil || last.Total != 1 || last.Items[0].Title != "08.md" || last.Skipped != 0 || last.NextScanOffset != 0 {
		t.Fatal(last, err)
	}
	if _, err := List(t.Context(), g, Query{ScanOffset: -1}); err == nil {
		t.Fatal("negative scan offset accepted")
	}
}
