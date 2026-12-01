package mailprofile_test

import (
	"path/filepath"
	"testing"

	"mailrail/internal/mailprofile"
)

func TestProfileLivesBesideInstalledBinaryAndGoRunUsesWorkingDirectory(t *testing.T) {
	root := t.TempDir()
	temp := filepath.Join(root, "temp")
	cwd := filepath.Join(root, "source")
	for _, tc := range []struct{ exe, dir string }{{filepath.Join(root, "install", "mailrail.exe"), filepath.Join(root, "install")}, {filepath.Join(temp, "go-build123", "b001", "exe", "mailrail.exe"), cwd}, {filepath.Join(root, "other", "go-build123", "b001", "exe", "mailrail.exe"), filepath.Join(root, "other", "go-build123", "b001", "exe")}} {
		if got, want := mailprofile.RuntimePath(tc.exe, temp, cwd), filepath.Join(tc.dir, "profile"); got != want {
			t.Fatalf("path=%q want=%q", got, want)
		}
	}
}
