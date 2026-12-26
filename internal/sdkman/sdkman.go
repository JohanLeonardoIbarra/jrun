// Package sdkman lee una instalación local de SDKMAN! sin ejecutarla.
package sdkman

import (
	"bufio"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Dir devuelve SDKMAN_DIR o ~/.sdkman.
func Dir() string {
	if d := os.Getenv("SDKMAN_DIR"); d != "" {
		return d
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".sdkman")
}

// Find busca una versión instalada: exacta o, si no, la mayor que empiece igual.
func Find(tool, version string) (string, bool) {
	dir := filepath.Join(Dir(), "candidates", tool)
	if st, err := os.Stat(filepath.Join(dir, version)); err == nil && st.IsDir() {
		return filepath.Join(dir, version), true
	}
	all := List(tool)
	for i := len(all) - 1; i >= 0; i-- {
		if strings.HasPrefix(filepath.Base(all[i]), version) {
			return all[i], true
		}
	}
	return "", false
}

// Current devuelve la versión activa de una herramienta.
func Current(tool string) (string, bool) {
	p, err := filepath.EvalSymlinks(filepath.Join(Dir(), "candidates", tool, "current"))
	return p, err == nil
}

// List devuelve las carpetas de las versiones instaladas, ordenadas por nombre.
func List(tool string) []string {
	dir := filepath.Join(Dir(), "candidates", tool)
	entries, _ := os.ReadDir(dir)
	var out []string
	for _, e := range entries {
		if e.Name() != "current" && !strings.HasPrefix(e.Name(), ".") {
			out = append(out, filepath.Join(dir, e.Name()))
		}
	}
	sort.Strings(out)
	return out
}

// ParseRC lee <dir>/.sdkmanrc. Si no existe devuelve un mapa vacío.
func ParseRC(dir string) (map[string]string, error) {
	values := map[string]string{}
	f, err := os.Open(filepath.Join(dir, ".sdkmanrc"))
	if errors.Is(err, os.ErrNotExist) {
		return values, nil
	} else if err != nil {
		return nil, err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line, _, _ := strings.Cut(sc.Text(), "#")
		if k, v, ok := strings.Cut(line, "="); ok && strings.TrimSpace(v) != "" {
			values[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
	}
	return values, sc.Err()
}
