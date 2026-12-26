package project

import (
	"os"
	"path/filepath"
	"testing"
)

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestDetect(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p := func(s string) string { return filepath.Join(base, filepath.FromSlash(s)) }
	write(t, p("g/settings.gradle"), "")
	write(t, p("g/app/build.gradle.kts"), "")
	write(t, p("solo/build.gradle"), "")
	write(t, p("m/pom.xml"), "<modules><module>libs/core</module></modules>")
	write(t, p("m/libs/core/pom.xml"), "<project/>")
	write(t, p("m/otro/pom.xml"), "<project/>")
	write(t, p("s/a/b/X.java"), "package a.b;\nclass X {}")
	write(t, p("s/Y.java"), "class Y {}")

	for _, c := range []struct{ name, dir, file, root, build string }{
		{"módulo gradle sube a settings", "g/app", "", "g", Gradle},
		{"gradle sin settings", "solo", "", "solo", Gradle},
		{"módulo maven anidado", "m/libs/core", "", "m", Maven},
		{"pom no declarado como módulo", "m/otro", "", "m/otro", Maven},
		{"carpeta simple", "s", "", "s", Simple},
		{"archivo con paquete", "s", "a/b/X.java", "s", Simple},
		{"archivo sin paquete", ".", "s/Y.java", "s", Simple},
		{"archivo dentro de un build", "s", "../g/app/Main.java", "g", Gradle},
	} {
		t.Run(c.name, func(t *testing.T) {
			if c.build == Gradle && c.file != "" {
				write(t, p("g/app/Main.java"), "class Main {}")
			}
			info, err := Detect(p(c.dir), c.file, p("home"))
			if err != nil {
				t.Fatal(err)
			}
			if info.Root != p(c.root) || info.Build != c.build {
				t.Errorf("got %s %s, want %s %s", info.Root, info.Build, p(c.root), c.build)
			}
		})
	}
}
