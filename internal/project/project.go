// Package project localiza la raíz del proyecto y su herramienta de build.
package project

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Tipos de proyecto que entiende el daemon.
const (
	Gradle = "gradle"
	Maven  = "maven"
	Simple = "simple"
)

// Info describe dónde está el proyecto y desde dónde se pidió ejecutarlo.
type Info struct {
	Root  string
	Dir   string
	Build string
	// File es el .java indicado por el usuario, o vacío.
	File string
	// State es donde se guardan el modelo, las clases y las cachés.
	State string
}

var packageRe = regexp.MustCompile(`(?m)^\s*package\s+([\w.]+)\s*;`)

// Detect busca hacia arriba desde dir (o desde la carpeta de file) la raíz del build.
func Detect(dir, file, home string) (*Info, error) {
	dir, err := canonical(dir)
	if err != nil {
		return nil, err
	}
	info := &Info{Dir: dir}
	from := dir
	if file != "" {
		if !filepath.IsAbs(file) {
			file = filepath.Join(dir, file)
		}
		if info.File, err = canonical(file); err != nil {
			return nil, err
		}
		from = filepath.Dir(info.File)
	}

	if root, build := findBuild(from); root != "" {
		info.Root, info.Build = root, build
	} else if info.Build = Simple; info.File != "" {
		if info.Root, err = packageRoot(info.File); err != nil {
			return nil, err
		}
		sum := sha256.Sum256([]byte(info.File))
		info.State = filepath.Join(home, "scratch", hex.EncodeToString(sum[:6]))
		return info, nil
	} else {
		info.Root = dir
	}
	info.State = filepath.Join(info.Root, ".jrun")
	return info, nil
}

func canonical(p string) (string, error) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	real, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", fmt.Errorf("no existe %s", abs)
	}
	return real, nil
}

func findBuild(from string) (root, build string) {
	for d := from; ; d = filepath.Dir(d) {
		if exists(d, "settings.gradle", "settings.gradle.kts", "build.gradle", "build.gradle.kts") {
			return gradleRoot(d), Gradle
		}
		if exists(d, "pom.xml") {
			return mavenRoot(d), Maven
		}
		if filepath.Dir(d) == d {
			return "", ""
		}
	}
}

func gradleRoot(dir string) string {
	for d := dir; ; d = filepath.Dir(d) {
		if exists(d, "settings.gradle", "settings.gradle.kts") {
			return d
		}
		if filepath.Dir(d) == d {
			return dir
		}
	}
}

// mavenRoot sube mientras la carpeta superior declare a esta como módulo.
func mavenRoot(dir string) string {
	for {
		found := ""
		for up := filepath.Dir(dir); filepath.Dir(up) != up; up = filepath.Dir(up) {
			data, err := os.ReadFile(filepath.Join(up, "pom.xml"))
			rel, _ := filepath.Rel(up, dir)
			if err == nil && regexp.MustCompile(`<module>\s*(\./)?`+regexp.QuoteMeta(filepath.ToSlash(rel))+`/?\s*</module>`).Match(data) {
				found = up
				break
			}
		}
		if found == "" {
			return dir
		}
		dir = found
	}
}

func packageRoot(file string) (string, error) {
	data, err := os.ReadFile(file)
	if err != nil {
		return "", err
	}
	dir := filepath.Dir(file)
	m := packageRe.FindSubmatch(data)
	if m == nil {
		return dir, nil
	}
	pkg := filepath.FromSlash(strings.ReplaceAll(string(m[1]), ".", "/"))
	if root, ok := strings.CutSuffix(dir, string(filepath.Separator)+pkg); ok && root != "" {
		return root, nil
	}
	return dir, nil
}

func exists(dir string, names ...string) bool {
	for _, n := range names {
		if st, err := os.Stat(filepath.Join(dir, n)); err == nil && !st.IsDir() {
			return true
		}
	}
	return false
}
