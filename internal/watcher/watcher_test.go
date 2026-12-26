package watcher

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestWatch(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "src")
	if err := os.MkdirAll(filepath.Join(src, "a"), 0o755); err != nil {
		t.Fatal(err)
	}
	w, err := New()
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	w.Set(map[string]bool{root: false, src: true})
	time.Sleep(50 * time.Millisecond)

	step := func(name, path string, want bool) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(filepath.Join(root, path)), 0o755); err != nil {
			t.Fatal(err)
		}
		time.Sleep(20 * time.Millisecond)
		if err := os.WriteFile(filepath.Join(root, path), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		wait := time.Second
		if !want {
			wait = 250 * time.Millisecond
		}
		select {
		case <-w.Changes:
			if !want {
				t.Errorf("%s: aviso inesperado", name)
			}
		case <-time.After(wait):
			if want {
				t.Errorf("%s: no hubo aviso", name)
			}
		}
	}
	step("fuente", "src/a/X.java", true)
	step("temporal de vim", "src/a/X.java~", false)
	step("archivo ajeno en la raíz", "notas.txt", false)
	step("build en la raíz", "build.gradle", true)
	step("carpeta nueva", "src/b/c/Y.java", true)
}
