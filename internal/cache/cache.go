package cache

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/johan/gradle-tools/internal/project"
)

const (
	cacheDirName  = ".jrun"
	cacheFileName = "cache.json"
)

// State stores the resolved classpath, main class, and build hash for a project.
type State struct {
	BuildHash   string              `json:"buildHash"`
	BuildSystem project.BuildSystem `json:"buildSystem"`
	MainClass   string              `json:"mainClass"`
	OutputDirs  []string            `json:"outputDirs"`
	Classpath   []string            `json:"classpath"`
	JavaVersion string              `json:"javaVersion"`
	UpdatedAt   time.Time           `json:"updatedAt"`
}

// Dir returns the .jrun directory path for a project root.
func Dir(projectDir string) string {
	return filepath.Join(projectDir, cacheDirName)
}

// FilePath returns the path to cache.json for a project root.
func FilePath(projectDir string) string {
	return filepath.Join(Dir(projectDir), cacheFileName)
}

// Load reads the cached state for projectDir. Returns (nil, nil) if no cache exists.
func Load(projectDir string) (*State, error) {
	data, err := os.ReadFile(FilePath(projectDir))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("read cache: %w", err)
	}
	var st State
	if err := json.Unmarshal(data, &st); err != nil {
		return nil, fmt.Errorf("parse cache: %w", err)
	}
	return &st, nil
}

// Save writes the state to <projectDir>/.jrun/cache.json.
func Save(projectDir string, st *State) error {
	if err := os.MkdirAll(Dir(projectDir), 0o755); err != nil {
		return fmt.Errorf("create cache dir: %w", err)
	}
	st.UpdatedAt = time.Now().UTC()
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal cache: %w", err)
	}
	if err := os.WriteFile(FilePath(projectDir), data, 0o644); err != nil {
		return fmt.Errorf("write cache: %w", err)
	}
	return nil
}

// Clear removes the .jrun cache directory for projectDir.
func Clear(projectDir string) error {
	return os.RemoveAll(Dir(projectDir))
}

// ComputeBuildHash hashes the project's build scripts, dependency descriptors,
// and active Java version to detect when classpath resolution must be re-run.
func ComputeBuildHash(info *project.Info) (string, error) {
	candidates := []string{
		".sdkmanrc",
		"build.gradle",
		"build.gradle.kts",
		"settings.gradle",
		"settings.gradle.kts",
		"gradle.properties",
		filepath.Join("gradle", "libs.versions.toml"),
		filepath.Join("gradle", "wrapper", "gradle-wrapper.properties"),
		"pom.xml",
		filepath.Join(".mvn", "maven.config"),
		filepath.Join(".mvn", "jvm.config"),
		filepath.Join(".mvn", "wrapper", "maven-wrapper.properties"),
	}
	sort.Strings(candidates)

	h := sha256.New()
	_, _ = fmt.Fprintf(h, "buildSystem=%s\n", info.BuildSystem)
	if req, ok := info.Tools["java"]; ok && req.Resolved {
		_, _ = fmt.Fprintf(h, "java=%s\n", req.Candidate.Version)
	}

	for _, rel := range candidates {
		full := filepath.Join(info.RootDir, rel)
		f, err := os.Open(full)
		if err != nil {
			continue
		}
		_, _ = fmt.Fprintf(h, "file=%s\n", rel)
		if _, err := io.Copy(h, f); err != nil {
			f.Close()
			return "", fmt.Errorf("hash %s: %w", rel, err)
		}
		f.Close()
		_, _ = h.Write([]byte("\n"))
	}

	return hex.EncodeToString(h.Sum(nil)), nil
}
