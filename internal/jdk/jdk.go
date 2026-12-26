// Package jdk encuentra los JDK instalados y elige cuál usar.
package jdk

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"

	"github.com/JohanLeonardoIbarra/jrun/internal/sdkman"
)

// MinDaemon es la versión mínima de Java con la que corre el daemon.
const MinDaemon = 17

// JDK es una instalación con compilador.
type JDK struct {
	Home    string
	Version int
	Full    string
	Source  string
}

// Load lee una instalación. Falla si no es un JDK (por ejemplo, si es solo un JRE).
func Load(home, source string) (JDK, bool) {
	home, err := filepath.EvalSymlinks(home)
	if err != nil {
		return JDK{}, false
	}
	if _, err := os.Stat(filepath.Join(home, "bin", "javac")); err != nil {
		return JDK{}, false
	}
	data, err := os.ReadFile(filepath.Join(home, "release"))
	if err != nil {
		return JDK{}, false
	}
	for _, line := range strings.Split(string(data), "\n") {
		if v, ok := strings.CutPrefix(strings.TrimSpace(line), "JAVA_VERSION="); ok {
			full := strings.Trim(v, `"`)
			return JDK{Home: home, Version: major(full), Full: full, Source: source}, true
		}
	}
	return JDK{}, false
}

func major(v string) int {
	v = strings.TrimPrefix(v, "1.")
	end := strings.IndexFunc(v, func(r rune) bool { return r < '0' || r > '9' })
	if end >= 0 {
		v = v[:end]
	}
	n, _ := strconv.Atoi(v)
	return n
}

// All devuelve los JDK encontrados, sin repetir y en orden de preferencia.
func All() []JDK {
	home, _ := os.UserHomeDir()
	var out []JDK
	seen := map[string]bool{}
	add := func(path, source string) {
		if path == "" {
			return
		}
		if j, ok := Load(path, source); ok && !seen[j.Home] {
			seen[j.Home] = true
			out = append(out, j)
		}
	}
	add(os.Getenv("JAVA_HOME"), "JAVA_HOME")
	if p, ok := sdkman.Current("java"); ok {
		add(p, "SDKMAN! (current)")
	}
	if p, err := exec.LookPath("javac"); err == nil {
		if real, err := filepath.EvalSymlinks(p); err == nil && real != "/usr/bin/javac" {
			add(filepath.Dir(filepath.Dir(real)), "PATH")
		}
	}
	for _, p := range sdkman.List("java") {
		add(p, "SDKMAN!")
	}
	globs := []string{filepath.Join(home, ".jdks", "*"), filepath.Join(home, ".gradle", "jdks", "*"), "/usr/lib/jvm/*"}
	if runtime.GOOS == "darwin" {
		globs = append(globs, "/Library/Java/JavaVirtualMachines/*/Contents/Home",
			filepath.Join(home, "Library/Java/JavaVirtualMachines/*/Contents/Home"),
			filepath.Join(home, ".gradle/jdks/*/Contents/Home"),
			filepath.Join(home, ".jdks/*/Contents/Home"))
	}
	for _, g := range globs {
		matches, _ := filepath.Glob(g)
		sort.Sort(sort.Reverse(sort.StringSlice(matches)))
		for _, m := range matches {
			add(m, filepath.Dir(m))
		}
	}
	return out
}

// ForProject elige el JDK del proyecto: .sdkmanrc y, si no dice nada, el primero disponible.
func ForProject(root string) (JDK, error) {
	rc, err := sdkman.ParseRC(root)
	if err != nil {
		return JDK{}, err
	}
	if v := rc["java"]; v != "" {
		if p, ok := sdkman.Find("java", v); ok {
			if j, ok := Load(p, ".sdkmanrc"); ok {
				return j, nil
			}
		}
		return JDK{}, fmt.Errorf(".sdkmanrc pide java %s y no está instalado: sdk install java %s", v, v)
	}
	all := All()
	if len(all) == 0 {
		return JDK{}, fmt.Errorf("no se encontró ningún JDK (JAVA_HOME, PATH, SDKMAN!, ~/.jdks); instala uno con: jrun jdk install")
	}
	return all[0], nil
}

// AtLeast busca un JDK con la versión pedida o, si no hay, el más cercano por encima.
func AtLeast(version int) (JDK, error) {
	var best JDK
	for _, j := range All() {
		if j.Version >= version && (best.Home == "" || j.Version < best.Version) {
			best = j
		}
	}
	if best.Home == "" {
		return JDK{}, fmt.Errorf("hace falta un JDK %d o superior; instálalo con: jrun jdk install %d", version, installable(version))
	}
	return best, nil
}

// installable propone una LTS para el daemon y la versión exacta para lo demás.
func installable(version int) int {
	if version == MinDaemon {
		return 21
	}
	return version
}
