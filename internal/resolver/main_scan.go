package resolver

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var (
	packageRe    = regexp.MustCompile(`(?m)^\s*package\s+([a-zA-Z0-9_.]+)\s*;`)
	springBootRe = regexp.MustCompile(`@SpringBootApplication\b`)
	mainMethodRe = regexp.MustCompile(`public\s+static\s+void\s+main\s*\(`)
)

// scanMainClass walks src/main/java to find a class annotated with @SpringBootApplication
// or falling back to any class containing public static void main(.
func scanMainClass(projectDir string) string {
	srcDir := filepath.Join(projectDir, "src", "main", "java")
	if _, err := os.Stat(srcDir); err != nil {
		return ""
	}

	var fallbackMain string
	var springMain string

	_ = filepath.WalkDir(srcDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(d.Name(), ".java") {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		content := string(data)
		if !mainMethodRe.MatchString(content) {
			return nil
		}

		className := strings.TrimSuffix(d.Name(), ".java")
		fqcn := className
		if m := packageRe.FindStringSubmatch(content); len(m) == 2 {
			fqcn = m[1] + "." + className
		}

		if springBootRe.MatchString(content) {
			springMain = fqcn
			return fs.SkipAll
		}
		if fallbackMain == "" {
			fallbackMain = fqcn
		}
		return nil
	})

	if springMain != "" {
		return springMain
	}
	return fallbackMain
}
