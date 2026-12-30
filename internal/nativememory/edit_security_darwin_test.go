package nativememory

import (
	"os/exec"
	"testing"
)

func restrictEditFixture(t *testing.T, path string) {
	t.Helper()
	if err := exec.Command("/bin/chmod", "+a", "everyone deny execute", path).Run(); err != nil {
		t.Fatal(err)
	}
}
