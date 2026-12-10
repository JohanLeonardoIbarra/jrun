package resolver

import (
	"os"
	"path/filepath"
	"testing"
)

func TestScanMainClass(t *testing.T) {
	dir := t.TempDir()
	pkgDir := filepath.Join(dir, "src", "main", "java", "com", "example", "demo")
	if err := os.MkdirAll(pkgDir, 0o755); err != nil {
		t.Fatal(err)
	}

	helperJava := `package com.example.demo;
public class Helper {
    public static void main(String[] args) {}
}
`
	appJava := `package com.example.demo;
import org.springframework.boot.autoconfigure.SpringBootApplication;

@SpringBootApplication
public class DemoApplication {
    public static void main(String[] args) {}
}
`
	if err := os.WriteFile(filepath.Join(pkgDir, "Helper.java"), []byte(helperJava), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pkgDir, "DemoApplication.java"), []byte(appJava), 0o644); err != nil {
		t.Fatal(err)
	}

	got := scanMainClass(dir)
	if got != "com.example.demo.DemoApplication" {
		t.Errorf("scanMainClass = %q, want com.example.demo.DemoApplication", got)
	}
}
