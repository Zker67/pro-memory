package model

// ResumePreference returns untrusted UI hints. Only an available target
// from the current, freshly verified session can be selected.
func (m *Model) ResumePreference(key string) (string, string) {
	return m.saved.Resume[key], m.saved.Resume["last"]
}

func (m *Model) RememberResume(key, target string, desktop bool) {
	if m.saved.Resume == nil {
		m.saved.Resume = make(map[string]string)
	}
	m.saved.Resume[key] = target
	if !desktop {
		m.saved.Resume["last"] = target
	}
}
