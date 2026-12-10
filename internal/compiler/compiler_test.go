package compiler

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestFindModifiedJavaFilesAndSyncResources(t *testing.T) {
	dir := t.TempDir()
	javaDir := filepath.Join(dir, "src", "main", "java", "com", "example")
	resDir := filepath.Join(dir, "src", "main", "resources")
	classesDir := filepath.Join(dir, "build", "classes", "java", "main")
	outResDir := filepath.Join(dir, "build", "resources", "main")

	for _, d := range []string{javaDir, resDir, filepath.Join(classesDir, "com", "example")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	appJava := filepath.Join(javaDir, "App.java")
	appClass := filepath.Join(classesDir, "com", "example", "App.class")
	if err := os.WriteFile(appJava, []byte("class App {}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(appClass, []byte("compiled"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Make App.class newer than App.java -> not modified
	now := time.Now()
	_ = os.Chtimes(appJava, now.Add(-10*time.Second), now.Add(-10*time.Second))
	_ = os.Chtimes(appClass, now, now)

	mod, err := FindModifiedJavaFiles(dir, classesDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(mod) != 0 {
		t.Errorf("expected 0 modified files, got %v", mod)
	}

	// Touch App.java newer than App.class -> modified
	_ = os.Chtimes(appJava, now.Add(5*time.Second), now.Add(5*time.Second))
	mod, err = FindModifiedJavaFiles(dir, classesDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(mod) != 1 || mod[0] != appJava {
		t.Errorf("expected [%s], got %v", appJava, mod)
	}

	// Resource sync
	ymlPath := filepath.Join(resDir, "application.yml")
	if err := os.WriteFile(ymlPath, []byte("server:\n  port: 8080\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	copied, err := SyncResources(dir, outResDir)
	if err != nil {
		t.Fatal(err)
	}
	if copied != 1 {
		t.Errorf("copied = %d, want 1", copied)
	}
	if _, err := os.Stat(filepath.Join(outResDir, "application.yml")); err != nil {
		t.Errorf("expected application.yml in %s: %v", outResDir, err)
	}
}

func TestHasAnnotationProcessors(t *testing.T) {
	if HasAnnotationProcessors([]string{"/repo/spring-boot-4.1.1.jar"}) {
		t.Error("expected false for spring-boot jar alone")
	}
	if !HasAnnotationProcessors([]string{"/repo/lombok-1.18.34.jar"}) {
		t.Error("expected true for lombok jar")
	}
	if !HasAnnotationProcessors([]string{"/repo/mapstruct-processor-1.5.5.Final.jar"}) {
		t.Error("expected true for mapstruct-processor jar")
	}
}
