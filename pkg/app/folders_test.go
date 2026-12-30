package app

import "testing"

func TestFolderRuleDraftConflict(t *testing.T) {
	home := t.TempDir()
	s := &Service{home: home}
	rules := []FolderRule{{Path: home, Mode: "off", Recursive: true}}
	if err := s.SetFolderRules(rules); err != nil {
		t.Fatal(err)
	}
	base := s.FolderRules()
	rules[0].Mode = "history"
	if _, err := s.SetConfig("folder_rules", folderRulesValue(rules)); err != nil {
		t.Fatal(err)
	}
	if err := s.SetFolderRulesFrom(nil, base); err == nil {
		t.Fatal("stale draft replaced a newer rule")
	}
	if s.Config().FolderMode(home) != "history" {
		t.Fatal("expected updated rule")
	}
	if err := s.SetFolderRules(nil); err != nil || len(s.FolderRules()) != 0 {
		t.Fatalf("clear rules: %v", err)
	}
}
