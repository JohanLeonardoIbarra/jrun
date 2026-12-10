package cache

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/johan/gradle-tools/internal/project"
	"github.com/johan/gradle-tools/internal/sdkman"
)

func TestSaveAndLoadCache(t *testing.T) {
	dir := t.TempDir()
	st := &State{
		BuildHash:   "abc123",
		BuildSystem: project.BuildGradle,
		MainClass:   "com.example.App",
		OutputDirs:  []string{filepath.Join(dir, "build/classes/java/main")},
		Classpath:   []string{filepath.Join(dir, "build/classes/java/main"), "/tmp/spring.jar"},
		JavaVersion: "21.0.5-tem",
	}

	if err := Save(dir, st); err != nil {
		t.Fatalf("Save error: %v", err)
	}

	loaded, err := Load(dir)
	if err != nil {
		t.Fatalf("Load error: %v", err)
	}
	if loaded == nil || loaded.BuildHash != "abc123" || loaded.MainClass != "com.example.App" {
		t.Fatalf("unexpected loaded state: %+v", loaded)
	}

	if err := Clear(dir); err != nil {
		t.Fatalf("Clear error: %v", err)
	}
	afterClear, err := Load(dir)
	if err != nil || afterClear != nil {
		t.Fatalf("expected nil after clear, got (%+v, %v)", afterClear, err)
	}
}

func TestComputeBuildHashChangesOnBuildFileEdit(t *testing.T) {
	dir := t.TempDir()
	buildFile := filepath.Join(dir, "build.gradle")
	if err := os.WriteFile(buildFile, []byte("dependencies {}"), 0o644); err != nil {
		t.Fatal(err)
	}

	info := &project.Info{
		RootDir:     dir,
		BuildSystem: project.BuildGradle,
		Tools: map[string]project.ToolRequirement{
			"java": {Resolved: true, Candidate: sdkman.Candidate{Version: "21"}},
		},
	}

	h1, err := ComputeBuildHash(info)
	if err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(buildFile, []byte("dependencies { implementation 'a:b:1' }"), 0o644); err != nil {
		t.Fatal(err)
	}
	h2, err := ComputeBuildHash(info)
	if err != nil {
		t.Fatal(err)
	}

	if h1 == h2 {
		t.Errorf("expected hash to change when build.gradle changed")
	}
}
