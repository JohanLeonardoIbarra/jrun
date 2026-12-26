package project

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
)

var unsafeName = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

// Clean borra .jrun y, de cada target, solo los archivos que escribió jrun. Lo demás (JAR, informes) no se toca.
func Clean(info *Info) (deleted int, err error) {
	var model struct {
		Modules []struct{ ID, Dir, Output, SingleFile string }
	}
	if err := readJSON(filepath.Join(info.State, "model.json"), &model); err != nil {
		return 0, err
	}
	for _, m := range model.Modules {
		if m.SingleFile != "" {
			continue // Su salida está dentro de State.
		}
		// Mismo nombre que Model.locate en el daemon.
		name := unsafeName.ReplaceAllString(m.ID, "_")
		if name == "" || name == "_" {
			name = "root"
		}
		var state struct {
			Outputs    map[string]string
			GenSources map[string]json.RawMessage
		}
		if err := readJSON(filepath.Join(info.State, "modules", name, "state.json"), &state); err != nil {
			return deleted, err
		}
		classes := m.Output
		if classes == "" {
			classes = filepath.Join(m.Dir, "target", "classes")
		}
		target := filepath.Dir(classes)
		for rel := range state.Outputs {
			deleted += remove(classes, rel, target)
		}
		for rel := range state.GenSources {
			deleted += remove(filepath.Join(target, "generated-sources", "annotations"), rel, target)
		}
		removeOwnTarget(target)
	}
	return deleted, os.RemoveAll(info.State)
}

func readJSON(file string, into any) error {
	data, err := os.ReadFile(file)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	// Un estado ilegible no debe impedir limpiar: se borrará con .jrun.
	_ = json.Unmarshal(data, into)
	return nil
}

// remove borra dir/rel y las carpetas que queden vacías, sin llegar a borrar target.
func remove(dir, rel, target string) int {
	if !filepath.IsLocal(rel) {
		return 0
	}
	file := filepath.Join(dir, rel)
	n := 0
	if os.Remove(file) == nil {
		n = 1
	}
	for d := filepath.Dir(file); d != target && len(d) > len(target); d = filepath.Dir(d) {
		if os.Remove(d) != nil {
			break
		}
	}
	return n
}

// removeOwnTarget borra target si lo creó jrun y solo queda su .gitignore.
func removeOwnTarget(target string) {
	entries, err := os.ReadDir(target)
	ignore := filepath.Join(target, ".gitignore")
	if err != nil || len(entries) != 1 || entries[0].Name() != ".gitignore" {
		return
	}
	if data, err := os.ReadFile(ignore); err == nil && string(data) == "*\n" {
		_ = os.Remove(ignore)
		_ = os.Remove(target)
	}
}
