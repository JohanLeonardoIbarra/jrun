package runner

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWriteArgfileAndBuildArgs(t *testing.T) {
	dir := t.TempDir()
	cp := []string{"/a/classes", "/b/lib/spring.jar"}

	argfile, err := WriteArgfile(dir, cp)
	if err != nil {
		t.Fatalf("WriteArgfile error: %v", err)
	}

	raw, err := os.ReadFile(argfile)
	if err != nil {
		t.Fatal(err)
	}
	wantCP := strings.Join(cp, string(os.PathListSeparator))
	if !strings.Contains(string(raw), wantCP) {
		t.Errorf("argfile content %q does not contain %q", string(raw), wantCP)
	}

	args := BuildArgs(argfile, Options{
		MainClass:   "com.example.App",
		FastStartup: true,
		JVMArgs:     []string{"-Xmx512m"},
		AppArgs:     []string{"--server.port=8081"},
	})

	got := strings.Join(args, " ")
	if !strings.Contains(got, "-XX:TieredStopAtLevel=1") {
		t.Errorf("expected -XX:TieredStopAtLevel=1 in args: %s", got)
	}
	if !strings.HasSuffix(got, "-Xmx512m com.example.App --server.port=8081") {
		t.Errorf("unexpected args tail: %s", got)
	}
}

func TestFindJavaBinaryFromEnv(t *testing.T) {
	fakeHome := t.TempDir()
	binDir := filepath.Join(fakeHome, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	fakeJava := filepath.Join(binDir, "java")
	if err := os.WriteFile(fakeJava, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	got, err := FindJavaBinary([]string{"JAVA_HOME=" + fakeHome})
	if err != nil {
		t.Fatalf("FindJavaBinary error: %v", err)
	}
	if got != fakeJava {
		t.Errorf("got %q, want %q", got, fakeJava)
	}
}
