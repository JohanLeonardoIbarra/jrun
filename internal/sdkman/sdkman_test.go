package sdkman

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseSdkmanrc(t *testing.T) {
	dir := t.TempDir()
	content := `
# Comment line
java=21.0.5-tem
gradle = 8.10.2
invalid_line_without_equals
maven=3.9.9
`
	if err := os.WriteFile(filepath.Join(dir, ".sdkmanrc"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	got, err := ParseSdkmanrc(dir)
	if err != nil {
		t.Fatalf("ParseSdkmanrc error: %v", err)
	}
	if got["java"] != "21.0.5-tem" {
		t.Errorf("java = %q, want %q", got["java"], "21.0.5-tem")
	}
	if got["gradle"] != "8.10.2" {
		t.Errorf("gradle = %q, want %q", got["gradle"], "8.10.2")
	}
	if got["maven"] != "3.9.9" {
		t.Errorf("maven = %q, want %q", got["maven"], "3.9.9")
	}
}

func TestListAndFindCandidates(t *testing.T) {
	root := t.TempDir()
	javaDir := filepath.Join(root, "candidates", "java")
	v17 := filepath.Join(javaDir, "17.0.9-graalce")
	v21 := filepath.Join(javaDir, "21.0.5-tem")
	if err := os.MkdirAll(v17, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(v21, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(v21, filepath.Join(javaDir, "current")); err != nil {
		t.Fatal(err)
	}

	mgr := &Manager{RootDir: root}
	list, err := mgr.ListCandidates("java")
	if err != nil {
		t.Fatalf("ListCandidates error: %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("len(list) = %d, want 2", len(list))
	}

	cur, ok, err := mgr.CurrentCandidate("java")
	if err != nil || !ok {
		t.Fatalf("CurrentCandidate = (%v, %v, %v), want ok", cur, ok, err)
	}
	if cur.Version != "21.0.5-tem" {
		t.Errorf("current version = %q, want 21.0.5-tem", cur.Version)
	}

	found, ok, err := mgr.FindCandidate("java", "17.0.9")
	if err != nil || !ok {
		t.Fatalf("FindCandidate prefix failed: ok=%v err=%v", ok, err)
	}
	if found.Version != "17.0.9-graalce" {
		t.Errorf("found version = %q, want 17.0.9-graalce", found.Version)
	}
}

func TestBuildEnv(t *testing.T) {
	base := []string{"JAVA_HOME=/old/java", "PATH=/usr/bin:/bin"}
	selections := map[string]Candidate{
		"java": {Tool: "java", Version: "21", Path: "/sdk/java/21"},
	}

	out := BuildEnv(base, selections)
	envMap := make(map[string]string)
	for _, entry := range out {
		k, v, _ := strings.Cut(entry, "=")
		envMap[k] = v
	}

	if envMap["JAVA_HOME"] != "/sdk/java/21" {
		t.Errorf("JAVA_HOME = %q, want /sdk/java/21", envMap["JAVA_HOME"])
	}
	wantPrefix := filepath.Join("/sdk/java/21", "bin") + string(os.PathListSeparator)
	if !strings.HasPrefix(envMap["PATH"], wantPrefix) {
		t.Errorf("PATH = %q, want prefix %q", envMap["PATH"], wantPrefix)
	}
}
