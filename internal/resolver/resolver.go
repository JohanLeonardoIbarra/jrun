package resolver

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/johan/gradle-tools/internal/cache"
	"github.com/johan/gradle-tools/internal/project"
)

// Result holds the resolved classpath, output directories, and main class.
type Result struct {
	MainClass  string   `json:"mainClass"`
	OutputDirs []string `json:"outputDirs"`
	Classpath  []string `json:"classpath"`
}

const gradleInitScript = `
allprojects { proj ->
    afterEvaluate {
        if (proj.path == ':' && proj.plugins.hasPlugin('java')) {
            proj.tasks.register('_jrunResolve') {
                doLast {
                    def outFile = proj.findProperty('jrunOutFile')
                    if (!outFile) {
                        throw new GradleException('Missing -PjrunOutFile')
                    }
                    def mainSet = proj.sourceSets.main
                    def cp = mainSet.runtimeClasspath.files.collect { it.absolutePath }
                    def outDirs = []
                    mainSet.output.classesDirs.files.each { outDirs.add(it.absolutePath) }
                    if (mainSet.output.resourcesDir != null) {
                        outDirs.add(mainSet.output.resourcesDir.absolutePath)
                    }

                    def mainCls = ''
                    if (proj.extensions.findByName('springBoot') != null) {
                        def sb = proj.extensions.findByName('springBoot')
                        if (sb.hasProperty('mainClass') && sb.mainClass.present) {
                            mainCls = sb.mainClass.get()
                        } else if (sb.hasProperty('mainClassName') && sb.mainClassName) {
                            mainCls = sb.mainClassName
                        }
                    }
                    if (!mainCls && proj.extensions.findByName('application') != null) {
                        def app = proj.extensions.findByName('application')
                        if (app.hasProperty('mainClass') && app.mainClass.present) {
                            mainCls = app.mainClass.get()
                        } else if (app.hasProperty('mainClassName') && app.mainClassName) {
                            mainCls = app.mainClassName
                        }
                    }

                    def payload = [
                        mainClass : mainCls,
                        outputDirs: outDirs,
                        classpath : cp
                    ]
                    new File(outFile.toString()).text = groovy.json.JsonOutput.toJson(payload)
                }
            }
        }
    }
}
`

// Resolve compiles the project and extracts its runtime classpath, output directories,
// and main class using Gradle or Maven.
func Resolve(ctx context.Context, info *project.Info, env []string, verbose bool) (*Result, error) {
	switch info.BuildSystem {
	case project.BuildGradle:
		return resolveGradle(ctx, info, env, verbose)
	case project.BuildMaven:
		return resolveMaven(ctx, info, env, verbose)
	default:
		return nil, fmt.Errorf("unsupported or unknown build system in %s", info.RootDir)
	}
}

// Compile invokes the build tool's incremental compile task (classes / compile).
func Compile(ctx context.Context, info *project.Info, env []string, verbose bool) error {
	switch info.BuildSystem {
	case project.BuildGradle:
		bin := gradleBinary(info)
		args := []string{"classes", "--console=plain"}
		return runCmd(ctx, info.RootDir, env, verbose, bin, args...)
	case project.BuildMaven:
		bin := mavenBinary(info)
		args := []string{"compile"}
		return runCmd(ctx, info.RootDir, env, verbose, bin, args...)
	default:
		return fmt.Errorf("unsupported build system: %s", info.BuildSystem)
	}
}

func resolveGradle(ctx context.Context, info *project.Info, env []string, verbose bool) (*Result, error) {
	cacheDir := cache.Dir(info.RootDir)
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		return nil, fmt.Errorf("create .jrun dir: %w", err)
	}

	initPath := filepath.Join(cacheDir, "init.gradle")
	if err := os.WriteFile(initPath, []byte(gradleInitScript), 0o644); err != nil {
		return nil, fmt.Errorf("write init.gradle: %w", err)
	}

	outPath := filepath.Join(cacheDir, "resolve.json")
	_ = os.Remove(outPath)

	bin := gradleBinary(info)
	args := []string{
		"classes",
		"_jrunResolve",
		"--init-script", initPath,
		"-PjrunOutFile=" + outPath,
		"--console=plain",
	}

	if err := runCmd(ctx, info.RootDir, env, verbose, bin, args...); err != nil {
		return nil, fmt.Errorf("gradle resolve failed: %w", err)
	}

	data, err := os.ReadFile(outPath)
	if err != nil {
		return nil, fmt.Errorf("read gradle resolve output: %w", err)
	}

	var res Result
	if err := json.Unmarshal(data, &res); err != nil {
		return nil, fmt.Errorf("parse gradle resolve output: %w", err)
	}

	if res.MainClass == "" {
		res.MainClass = scanMainClass(info.RootDir)
	}
	return &res, nil
}

func resolveMaven(ctx context.Context, info *project.Info, env []string, verbose bool) (*Result, error) {
	cacheDir := cache.Dir(info.RootDir)
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		return nil, fmt.Errorf("create .jrun dir: %w", err)
	}

	cpFile := filepath.Join(cacheDir, "mvn-classpath.txt")
	_ = os.Remove(cpFile)

	bin := mavenBinary(info)
	args := []string{
		"compile",
		"dependency:build-classpath",
		"-Dmdep.outputFile=" + cpFile,
		"-Dmdep.includeScope=runtime",
	}
	if !verbose {
		args = append(args, "-q")
	}

	if err := runCmd(ctx, info.RootDir, env, verbose, bin, args...); err != nil {
		return nil, fmt.Errorf("maven resolve failed: %w", err)
	}

	targetClasses := filepath.Join(info.RootDir, "target", "classes")
	cp := []string{targetClasses}

	if raw, err := os.ReadFile(cpFile); err == nil {
		trimmed := strings.TrimSpace(string(raw))
		if trimmed != "" {
			for _, entry := range strings.Split(trimmed, string(os.PathListSeparator)) {
				entry = strings.TrimSpace(entry)
				if entry != "" {
					cp = append(cp, entry)
				}
			}
		}
	}

	mainCls := evaluateMavenMainClass(ctx, info, env, bin)
	if mainCls == "" {
		mainCls = scanMainClass(info.RootDir)
	}

	return &Result{
		MainClass:  mainCls,
		OutputDirs: []string{targetClasses},
		Classpath:  cp,
	}, nil
}

func evaluateMavenMainClass(ctx context.Context, info *project.Info, env []string, bin string) string {
	for _, expr := range []string{"start-class", "exec.mainClass", "spring-boot.run.mainClass"} {
		cmd := exec.CommandContext(ctx, bin, "help:evaluate", "-Dexpression="+expr, "-q", "-DforceStdout")
		cmd.Dir = info.RootDir
		cmd.Env = env
		out, err := cmd.Output()
		if err != nil {
			continue
		}
		val := strings.TrimSpace(string(out))
		if val != "" && !strings.Contains(val, "null object") && !strings.Contains(val, "${") {
			return val
		}
	}
	return ""
}

func gradleBinary(info *project.Info) string {
	if info.WrapperPath != "" {
		return info.WrapperPath
	}
	return "gradle"
}

func mavenBinary(info *project.Info) string {
	if info.WrapperPath != "" {
		return info.WrapperPath
	}
	return "mvn"
}

func runCmd(ctx context.Context, dir string, env []string, verbose bool, name string, args ...string) error {
	if verbose {
		fmt.Printf("[jrun] exec: %s %s\n", name, strings.Join(args, " "))
	}
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	cmd.Env = env
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}
