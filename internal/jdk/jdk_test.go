package jdk

import (
	"os"
	"path/filepath"
	"testing"
)

func fake(t *testing.T, dir, version string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string]string{"bin/javac": "", "release": "IMPLEMENTOR=\"X\"\nJAVA_VERSION=\"" + version + "\"\n"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestSelection(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", "")
	t.Setenv("SDKMAN_DIR", filepath.Join(home, ".sdkman"))
	t.Setenv("JAVA_HOME", fake(t, filepath.Join(home, "ocho"), "1.8.0_402"))
	fake(t, filepath.Join(home, ".jdks", "a"), "17.0.9")
	fake(t, filepath.Join(home, ".sdkman", "candidates", "java", "21.0.5-tem"), "21.0.5")

	root := t.TempDir()
	if j, err := ForProject(root); err != nil || j.Version != 8 {
		t.Errorf("sin .sdkmanrc se esperaba JAVA_HOME: %+v %v", j, err)
	}
	if j, err := AtLeast(MinDaemon); err != nil || j.Version != 17 {
		t.Errorf("AtLeast(17) = %+v %v", j, err)
	}
	if j, err := AtLeast(18); err != nil || j.Version != 21 {
		t.Errorf("AtLeast(18) = %+v %v", j, err)
	}
	for rc, want := range map[string]int{"java=21": 21, "java=11.0.1-tem": 0} {
		if err := os.WriteFile(filepath.Join(root, ".sdkmanrc"), []byte(rc), 0o644); err != nil {
			t.Fatal(err)
		}
		if j, err := ForProject(root); j.Version != want || (err == nil) != (want != 0) {
			t.Errorf("%s = %+v %v", rc, j, err)
		}
	}
}
