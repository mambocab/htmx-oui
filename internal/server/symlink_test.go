package server

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A page file that is a symbolic link to a file outside the directory is not a page: the
// daemon does not serve, check, patch or stream through it, at startup or when the link
// appears later, and the file it points to is never written. A link to a file inside the
// directory is a page like any other.
func TestPageSymlinkOutsideDirRefused(t *testing.T) {
	dir, outside := t.TempDir(), t.TempDir()
	secret := filepath.Join(outside, "secret.oui")
	secretSrc := "root = Stack([TextContent(\"outside secret\")])\n"
	os.WriteFile(secret, []byte(secretSrc), 0o644)
	inside := "root = Stack([TextContent(\"inside\")])\n"
	os.WriteFile(filepath.Join(dir, "real.oui"), []byte(inside), 0o644)
	if err := os.Symlink(secret, filepath.Join(dir, "early.oui")); err != nil {
		t.Skip("no symlinks here:", err)
	}
	os.Symlink(filepath.Join(dir, "real.oui"), filepath.Join(dir, "alias.oui"))
	os.Symlink(filepath.Join("..", filepath.Base(outside), "secret.oui"), filepath.Join(dir, "relative.oui"))
	s := runDaemon(t, dir)
	os.Symlink(secret, filepath.Join(dir, "late.oui")) // after the startup scan: the watcher
	time.Sleep(400 * time.Millisecond)

	if !waitFor(3*time.Second, func() bool { return loadedSrc(s, "alias") == inside }) {
		t.Errorf("a link to a file inside the directory is not served: %q", loadedSrc(s, "alias"))
	}
	for _, name := range []string{"early", "late", "relative"} {
		if got := loadedSrc(s, name); got != "" {
			t.Errorf("%s.oui links outside the directory and is served: %q", name, got)
		}
		for _, req := range [][3]string{{"GET", "/p/" + name, ""}, {"GET", "/api/page/" + name, ""},
			{"GET", "/api/status/" + name, ""}, {"POST", "/api/patch/" + name, "root = Stack([TextContent(\"patched\")])\n"}} {
			w := serveAPI(s, req[0], req[1], req[2])
			if w.Code == 200 || strings.Contains(w.Body.String(), "outside secret") {
				t.Errorf("%s %s answered %d: %.200s", req[0], req[1], w.Code, w.Body)
			}
		}
	}
	if b, _ := os.ReadFile(secret); string(b) != secretSrc {
		t.Errorf("the file outside the directory was changed: %q", b)
	}
}
