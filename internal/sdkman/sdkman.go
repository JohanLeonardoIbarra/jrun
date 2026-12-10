package sdkman

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
)

// SupportedTools lists the primary SDKMAN candidate types managed by jrun.
var SupportedTools = []string{"java", "gradle", "maven"}

// Candidate represents a single installed SDKMAN tool version.
type Candidate struct {
	Tool      string
	Version   string
	Path      string
	IsCurrent bool
}

// Manager interacts with a local SDKMAN installation.
type Manager struct {
	RootDir string
}

// NewManager creates a Manager using SDKMAN_DIR if set, otherwise ~/.sdkman.
func NewManager() (*Manager, error) {
	root := os.Getenv("SDKMAN_DIR")
	if root == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, fmt.Errorf("resolve home directory: %w", err)
		}
		root = filepath.Join(home, ".sdkman")
	}
	return &Manager{RootDir: root}, nil
}

// InitScriptPath returns the path to sdkman-init.sh.
func (m *Manager) InitScriptPath() string {
	return filepath.Join(m.RootDir, "bin", "sdkman-init.sh")
}

// IsInstalled reports whether SDKMAN appears to be installed at RootDir.
func (m *Manager) IsInstalled() bool {
	info, err := os.Stat(m.InitScriptPath())
	return err == nil && !info.IsDir()
}

// CandidatesDir returns the directory containing installed versions for a tool.
func (m *Manager) CandidatesDir(tool string) string {
	return filepath.Join(m.RootDir, "candidates", tool)
}

// ListCandidates returns all installed versions for the given tool, sorted by version.
// If the tool has no candidates directory, it returns an empty slice and nil error.
func (m *Manager) ListCandidates(tool string) ([]Candidate, error) {
	dir := m.CandidatesDir(tool)
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("read candidates for %s: %w", tool, err)
	}

	currentVersion := m.currentVersion(dir)
	var result []Candidate
	for _, entry := range entries {
		name := entry.Name()
		if name == "current" || strings.HasPrefix(name, ".") {
			continue
		}
		fullPath := filepath.Join(dir, name)
		info, err := os.Stat(fullPath)
		if err != nil || !info.IsDir() {
			continue
		}
		result = append(result, Candidate{
			Tool:      tool,
			Version:   name,
			Path:      fullPath,
			IsCurrent: name == currentVersion,
		})
	}

	sort.Slice(result, func(i, j int) bool {
		return result[i].Version < result[j].Version
	})
	return result, nil
}

// currentVersion resolves the "current" symlink inside a candidate tool directory.
func (m *Manager) currentVersion(toolDir string) string {
	target, err := os.Readlink(filepath.Join(toolDir, "current"))
	if err != nil {
		return ""
	}
	return filepath.Base(target)
}

// CurrentCandidate returns the candidate marked as "current" for the given tool.
func (m *Manager) CurrentCandidate(tool string) (Candidate, bool, error) {
	candidates, err := m.ListCandidates(tool)
	if err != nil {
		return Candidate{}, false, err
	}
	for _, c := range candidates {
		if c.IsCurrent {
			return c, true, nil
		}
	}
	return Candidate{}, false, nil
}

// FindCandidate looks up an installed candidate by exact version or unique prefix.
func (m *Manager) FindCandidate(tool, version string) (Candidate, bool, error) {
	candidates, err := m.ListCandidates(tool)
	if err != nil {
		return Candidate{}, false, err
	}
	for _, c := range candidates {
		if c.Version == version {
			return c, true, nil
		}
	}
	for _, c := range candidates {
		if strings.HasPrefix(c.Version, version) {
			return c, true, nil
		}
	}
	return Candidate{}, false, nil
}

// Install installs a tool version via SDKMAN by sourcing sdkman-init.sh in bash.
func (m *Manager) Install(ctx context.Context, tool, version string) error {
	if !m.IsInstalled() {
		return fmt.Errorf("sdkman not found at %s", m.RootDir)
	}
	if tool == "" || version == "" {
		return fmt.Errorf("tool and version are required")
	}

	// sdkman-init.sh expects a POSIX/bash-compatible shell with SDKMAN_DIR set.
	script := fmt.Sprintf(
		`export SDKMAN_DIR=%q; source %q && sdk install %s %s`,
		m.RootDir, m.InitScriptPath(), shellQuote(tool), shellQuote(version),
	)
	cmd := exec.CommandContext(ctx, "bash", "-c", script)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	cmd.Stdin = os.Stdin
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("sdk install %s %s: %w", tool, version, err)
	}
	return nil
}

// ParseSdkmanrc reads key=value pairs from <dir>/.sdkmanrc.
// Returns an empty map and nil error if .sdkmanrc does not exist.
func ParseSdkmanrc(dir string) (map[string]string, error) {
	path := filepath.Join(dir, ".sdkmanrc")
	f, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return map[string]string{}, nil
		}
		return nil, fmt.Errorf("open .sdkmanrc: %w", err)
	}
	defer f.Close()

	values := make(map[string]string)
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, val, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		val = strings.TrimSpace(val)
		if key != "" && val != "" {
			values[key] = val
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("read .sdkmanrc: %w", err)
	}
	return values, nil
}

// BuildEnv returns a copy of baseEnv with JAVA_HOME, GRADLE_HOME, MAVEN_HOME,
// and PATH updated for the given selected candidates.
func BuildEnv(baseEnv []string, selections map[string]Candidate) []string {
	envMap := make(map[string]string, len(baseEnv))
	order := make([]string, 0, len(baseEnv))
	for _, entry := range baseEnv {
		k, v, ok := strings.Cut(entry, "=")
		if !ok {
			continue
		}
		if _, seen := envMap[k]; !seen {
			order = append(order, k)
		}
		envMap[k] = v
	}

	var binDirs []string
	setHome := func(envKey string, tool string) {
		c, ok := selections[tool]
		if !ok || c.Path == "" {
			return
		}
		if _, seen := envMap[envKey]; !seen {
			order = append(order, envKey)
		}
		envMap[envKey] = c.Path
		binDirs = append(binDirs, filepath.Join(c.Path, "bin"))
	}

	// Deterministic order for PATH prepending.
	setHome("JAVA_HOME", "java")
	setHome("GRADLE_HOME", "gradle")
	setHome("MAVEN_HOME", "maven")

	if len(binDirs) > 0 {
		existingPath := envMap["PATH"]
		if existingPath != "" {
			binDirs = append(binDirs, existingPath)
		}
		if _, seen := envMap["PATH"]; !seen {
			order = append(order, "PATH")
		}
		envMap["PATH"] = strings.Join(binDirs, string(os.PathListSeparator))
	}

	out := make([]string, 0, len(order))
	for _, k := range order {
		out = append(out, k+"="+envMap[k])
	}
	return out
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'"
}
