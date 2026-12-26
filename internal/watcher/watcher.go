// Package watcher avisa cuando cambian los archivos de un proyecto.
package watcher

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/fsnotify/fsnotify"
)

const debounce = 50 * time.Millisecond

// Watcher agrupa ráfagas de cambios en un solo aviso.
type Watcher struct {
	// Changes recibe un aviso por cada ráfaga. El daemon averigua qué cambió.
	Changes chan struct{}

	fs   *fsnotify.Watcher
	set  chan map[string]bool
	done chan struct{}
}

// New crea un vigilante sin carpetas.
func New() (*Watcher, error) {
	f, err := fsnotify.NewWatcher()
	if err != nil {
		return nil, fmt.Errorf("no se pueden vigilar archivos: %w", err)
	}
	w := &Watcher{Changes: make(chan struct{}, 1), fs: f, set: make(chan map[string]bool), done: make(chan struct{})}
	go w.loop()
	return w, nil
}

// Set añade carpetas; el valor indica si también se vigilan sus subcarpetas.
func (w *Watcher) Set(dirs map[string]bool) {
	select {
	case w.set <- dirs:
	case <-w.done:
	}
}

// Close detiene la vigilancia.
func (w *Watcher) Close() { _ = w.fs.Close() }

func (w *Watcher) loop() {
	defer close(w.done)
	recursive := map[string]bool{}
	var timer <-chan time.Time
	for {
		select {
		case dirs := <-w.set:
			for d, rec := range dirs {
				if was, ok := recursive[d]; ok && (was || !rec) {
					continue
				}
				recursive[d] = rec
				if rec {
					w.addTree(d)
				} else {
					w.add(d)
				}
			}
		case ev, ok := <-w.fs.Events:
			if !ok {
				return
			}
			if ev.Op == fsnotify.Chmod {
				continue
			}
			deep := inside(recursive, ev.Name)
			if ev.Has(fsnotify.Create) && deep {
				if st, err := os.Stat(ev.Name); err == nil && st.IsDir() {
					w.addTree(ev.Name)
				}
			}
			if relevant(ev.Name, deep) {
				timer = time.After(debounce)
			}
		case <-timer:
			timer = nil
			select {
			case w.Changes <- struct{}{}:
			default:
			}
		case err, ok := <-w.fs.Errors:
			if !ok {
				return
			}
			fmt.Fprintf(os.Stderr, "[jrun] vigilancia de archivos: %v\n", err)
		}
	}
}

func inside(dirs map[string]bool, path string) bool {
	for d := filepath.Dir(path); ; d = filepath.Dir(d) {
		if dirs[d] {
			return true
		}
		if filepath.Dir(d) == d {
			return false
		}
	}
}

// relevant descarta temporales de editores. Fuera de las carpetas de fuentes solo cuentan .java y archivos de build.
func relevant(path string, deep bool) bool {
	n := filepath.Base(path)
	if strings.HasSuffix(n, "~") || strings.HasPrefix(n, ".#") || strings.HasSuffix(n, ".swp") ||
		strings.HasSuffix(n, ".swx") || strings.HasSuffix(n, ".tmp") || n == "4913" || strings.HasSuffix(n, "___jb_tmp___") {
		return false
	}
	if deep {
		return true
	}
	switch filepath.Ext(n) {
	case ".java", ".gradle", ".kts":
		return true
	}
	return n == "pom.xml" || n == "gradle.properties" || n == ".sdkmanrc"
}

func (w *Watcher) add(dir string) {
	if err := w.fs.Add(dir); err != nil && !os.IsNotExist(err) {
		fmt.Fprintf(os.Stderr, "[jrun] no se puede vigilar %s: %v\n", dir, err)
	}
}

func (w *Watcher) addTree(root string) {
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || !d.IsDir() {
			return nil
		}
		switch d.Name() {
		case ".git", ".jrun", ".gradle", ".idea", "node_modules", "build", "target":
			// Un paquete Java también puede llamarse build o target: solo se omiten en la raíz o junto a src.
			_, err := os.Stat(filepath.Join(filepath.Dir(path), "src"))
			if filepath.Dir(path) == root || err == nil {
				return fs.SkipDir
			}
		}
		w.add(path)
		return nil
	})
}
