package project

import (
	"fmt"
	"path/filepath"
	"os"

	"github.com/johan/gradle-tools/internal/sdkman"
)

// BuildSystem identifies the project's primary build tool.
type BuildSystem string

const (
	BuildUnknown BuildSystem = "unknown"
	BuildGradle  BuildSystem = "gradle"
	BuildMaven   BuildSystem = "maven"
)

// ToolRequirement describes the desired and resolved state of a tool for a project.
type ToolRequirement struct {
	Tool             string
	RequestedVersion string
	Source           string // ".sdkmanrc", "sdkman-current", or ""
	Candidate        sdkman.Candidate
	Resolved         bool
	Missing          bool
}

// Info holds detected metadata and resolved toolchains for a project directory.
type Info struct {
	RootDir       string
	BuildSystem   BuildSystem
	BuildFile     string
	WrapperPath   string
	HasSdkmanrc   bool
	SdkmanrcRaw   map[string]string
	Tools         map[string]ToolRequirement
}

// Detect inspects dir for Gradle/Maven project files, wrappers, and .sdkmanrc,
// then resolves tool versions against the provided sdkman.Manager.
func Detect(dir string, mgr *sdkman.Manager) (*Info, error) {
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return nil, fmt.Errorf("resolve project path: %w", err)
	}

	info := &Info{
		RootDir:     absDir,
		BuildSystem: BuildUnknown,
		Tools:       make(map[string]ToolRequirement),
	}

	detectBuildSystem(info)

	rc, err := sdkman.ParseSdkmanrc(absDir)
	if err != nil {
		return nil, err
	}
	info.SdkmanrcRaw = rc
	info.HasSdkmanrc = fileExists(filepath.Join(absDir, ".sdkmanrc"))

	for _, tool := range sdkman.SupportedTools {
		req := ToolRequirement{Tool: tool}
		if ver, ok := rc[tool]; ok && ver != "" {
			req.RequestedVersion = ver
			req.Source = ".sdkmanrc"
			if mgr != nil {
				cand, found, err := mgr.FindCandidate(tool, ver)
				if err != nil {
					return nil, err
				}
				if found {
					req.Candidate = cand
					req.Resolved = true
				} else {
					req.Missing = true
				}
			} else {
				req.Missing = true
			}
		} else if mgr != nil {
			cand, found, err := mgr.CurrentCandidate(tool)
			if err != nil {
				return nil, err
			}
			if found {
				req.RequestedVersion = cand.Version
				req.Source = "sdkman-current"
				req.Candidate = cand
				req.Resolved = true
			}
		}
		info.Tools[tool] = req
	}

	return info, nil
}

// SelectedCandidates returns a map of resolved SDKMAN candidates suitable for sdkman.BuildEnv.
func (i *Info) SelectedCandidates() map[string]sdkman.Candidate {
	selected := make(map[string]sdkman.Candidate)
	for tool, req := range i.Tools {
		if req.Resolved {
			selected[tool] = req.Candidate
		}
	}
	return selected
}

func detectBuildSystem(info *Info) {
	gradleFiles := []string{"build.gradle.kts", "build.gradle", "settings.gradle.kts", "settings.gradle"}
	for _, f := range gradleFiles {
		candidate := filepath.Join(info.RootDir, f)
		if fileExists(candidate) {
			info.BuildSystem = BuildGradle
			info.BuildFile = candidate
			if w := filepath.Join(info.RootDir, "gradlew"); fileExists(w) {
				info.WrapperPath = w
			}
			return
		}
	}

	pom := filepath.Join(info.RootDir, "pom.xml")
	if fileExists(pom) {
		info.BuildSystem = BuildMaven
		info.BuildFile = pom
		if w := filepath.Join(info.RootDir, "mvnw"); fileExists(w) {
			info.WrapperPath = w
		}
	}
}

func fileExists(path string) bool {
	st, err := os.Stat(path)
	return err == nil && !st.IsDir()
}
