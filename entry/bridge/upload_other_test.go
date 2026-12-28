//go:build !windows

package bridge

import (
	"os"
	"testing"
)

func checkUploadAccess(t *testing.T, file string, perm os.FileMode) {
	t.Helper()
	if stat, err := os.Stat(file); err != nil || stat.Mode().Perm() != perm {
		t.Fatal(file, err)
	}
}
