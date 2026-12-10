package project

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/johan/gradle-tools/internal/sdkman"
)

func TestDetectGradleAndSdkmanrc(t *testing.T) {
	sdkRoot := t.TempDir()
	java17 := filepath.Join(sdkRoot, "candidates", "java", "17.0.9-graalce")
	if err := os.MkdirAll(java17, 0o755); err != nil {
		t.Fatal(err)
	}
	mgr := &sdkman.Manager{RootDir: sdkRoot}

	projDir := t.TempDir()
	for _, name := range []string{"build.gradle.kts", "gradlew"} {
		if err := os.WriteFile(filepath.Join(projDir, name), []byte(""), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	rc := "java=17.0.9-graalce\ngradle=8.10.2\n"
	if err := os.WriteFile(filepath.Join(projDir, ".sdkmanrc"), []byte(rc), 0o644); err != nil {
		t.Fatal(err)
	}

	info, err := Detect(projDir, mgr)
	if err != nil {
		t.Fatalf("Detect error: %v", err)
	}
	if info.BuildSystem != BuildGradle {
		t.Errorf("BuildSystem = %q, want %q", info.BuildSystem, BuildGradle)
	}
	if info.WrapperPath == "" {
		t.Error("expected WrapperPath to be detected")
	}
	if !info.Tools["java"].Resolved || info.Tools["java"].Candidate.Version != "17.0.9-graalce" {
		t.Errorf("expected java 17.0.9-graalce resolved, got %+v", info.Tools["java"])
	}
	if !info.Tools["gradle"].Missing {
		t.Errorf("expected gradle 8.10.2 to be marked Missing, got %+v", info.Tools["gradle"])
	}
}

func TestDetectMaven(t *testing.T) {
	projDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(projDir, "pom.xml"), []byte("<project/>"), 0o644); err != nil {
		t.Fatal(err)
	}

	info, err := Detect(projDir, nil)
	if err != nil {
		t.Fatalf("Detect error: %v", err)
	}
	if info.BuildSystem != BuildMaven {
		t.Errorf("BuildSystem = %q, want %q", info.BuildSystem, BuildMaven)
	}
}
