package store

// HistoryReference projects a workbench selection onto the selected project's
// transcript. Only authorized reads can resolve the resulting reference.
func (t HistoryThread) HistoryReference() string {
	if t.Host == "" || t.root == "" || t.Session == "" || t.Project == "" {
		return ""
	}
	return HistoryRef(t.Host, t.root, t.Session, t.Project)
}
