package watcher

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/fsnotify/fsnotify"
)

// Event summarizes a debounced batch of filesystem changes.
type Event struct {
	Files            []string
	BuildFileChanged bool
}

// IsIgnoredDir reports whether a directory should be skipped by the watcher.
func IsIgnoredDir(name string) bool {
	switch name {
	case ".git", ".jrun", ".gradle", ".idea", "build", "target", "out", "node_modules":
		return true
	default:
		return false
	}
}

// IsBuildFile reports whether a changed path is a build/toolchain configuration file.
func IsBuildFile(path string) bool {
	base := filepath.Base(path)
	switch base {
	case "build.gradle", "build.gradle.kts", "settings.gradle", "settings.gradle.kts",
		"gradle.properties", "libs.versions.toml", "pom.xml", ".sdkmanrc":
		return true
	default:
		return false
	}
}

// IsRelevantFile reports whether a file change should trigger a compile/reload cycle.
func IsRelevantFile(path string) bool {
	if IsBuildFile(path) {
		return true
	}
	ext := strings.ToLower(filepath.Ext(path))
	switch ext {
	case ".java", ".kt", ".yml", ".yaml", ".properties", ".xml", ".sql", ".html", ".json":
		return true
	default:
		return false
	}
}

// Watch monitors projectDir for source, resource, and build-file changes,
// calling onChange with debounced batches until ctx is canceled.
func Watch(ctx context.Context, projectDir string, debounce time.Duration, onChange func(Event)) error {
	if debounce <= 0 {
		debounce = 200 * time.Millisecond
	}

	w, err := fsnotify.NewWatcher()
	if err != nil {
		return fmt.Errorf("create fsnotify watcher: %w", err)
	}
	defer w.Close()

	// Watch project root for build files (.sdkmanrc, build.gradle*, pom.xml).
	if err := w.Add(projectDir); err != nil {
		return fmt.Errorf("watch %s: %w", projectDir, err)
	}

	for _, sub := range []string{filepath.Join("src", "main"), "gradle"} {
		target := filepath.Join(projectDir, sub)
		if _, err := os.Stat(target); err == nil {
			if err := addRecursive(w, target); err != nil {
				return err
			}
		}
	}

	var timer *time.Timer
	var timerCh <-chan time.Time
	pending := make(map[string]struct{})
	buildChanged := false

	flush := func() {
		if len(pending) == 0 {
			return
		}
		files := make([]string, 0, len(pending))
		for f := range pending {
			files = append(files, f)
		}
		ev := Event{
			Files:            files,
			BuildFileChanged: buildChanged,
		}
		pending = make(map[string]struct{})
		buildChanged = false
		onChange(ev)
	}

	for {
		select {
		case <-ctx.Done():
			if timer != nil {
				timer.Stop()
			}
			return nil
		case ev, ok := <-w.Events:
			if !ok {
				return nil
			}
			if ev.Has(fsnotify.Create) {
				if st, err := os.Stat(ev.Name); err == nil && st.IsDir() && !IsIgnoredDir(filepath.Base(ev.Name)) {
					_ = addRecursive(w, ev.Name)
				}
			}
			if !ev.Has(fsnotify.Write) && !ev.Has(fsnotify.Create) && !ev.Has(fsnotify.Remove) && !ev.Has(fsnotify.Rename) {
				continue
			}
			if !IsRelevantFile(ev.Name) {
				continue
			}
			pending[ev.Name] = struct{}{}
			if IsBuildFile(ev.Name) {
				buildChanged = true
			}
			if timer == nil {
				timer = time.NewTimer(debounce)
				timerCh = timer.C
			} else {
				if !timer.Stop() {
					select {
					case <-timer.C:
					default:
					}
				}
				timer.Reset(debounce)
			}
		case <-timerCh:
			timerCh = nil
			timer = nil
			flush()
		case err, ok := <-w.Errors:
			if !ok {
				return nil
			}
			fmt.Fprintf(os.Stderr, "[jrun] watch error: %v\n", err)
		}
	}
}

func addRecursive(w *fsnotify.Watcher, root string) error {
	return filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if IsIgnoredDir(d.Name()) {
				return fs.SkipDir
			}
			return w.Add(path)
		}
		return nil
	})
}
