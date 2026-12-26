package sdkman

import (
	"os"
	"path/filepath"
	"testing"
)

func TestFindAndRC(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("SDKMAN_DIR", dir)
	for _, v := range []string{"17.0.9-tem", "21.0.2-tem", "21.0.5-tem"} {
		if err := os.MkdirAll(filepath.Join(dir, "candidates", "java", v), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for version, want := range map[string]string{"21.0.2-tem": "21.0.2-tem", "21": "21.0.5-tem", "11": ""} {
		got, ok := Find("java", version)
		if ok != (want != "") || (ok && filepath.Base(got) != want) {
			t.Errorf("Find(%s) = %q, %v; want %q", version, got, ok, want)
		}
	}

	rc := "# comentario\njava=21.0.2-tem # nota\ngradle = 8.5\nvacio=\n"
	if err := os.WriteFile(filepath.Join(dir, ".sdkmanrc"), []byte(rc), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := ParseRC(dir)
	if err != nil || len(got) != 2 || got["java"] != "21.0.2-tem" || got["gradle"] != "8.5" {
		t.Errorf("ParseRC = %v, %v", got, err)
	}
}
