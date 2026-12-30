// Package native reads authorised local conversation files independently of hooks.
package native

// Cursor holds the last complete record boundary and adapter metadata, never prompts.
type Cursor struct {
	Offset int64
	State  string
}

// Record retains original turns before condensation. Timestamps are Unix seconds.
type Record struct {
	ID, Session, OwnerSession, Parent, Branch, CWD, Role, Text string
	Timestamp                                                  int64
	ModifiedFiles                                              []string
	Subagent, HistoryOnly                                      bool
}

type Report struct {
	Files, Changed, Added, Skipped, Errors int
}
