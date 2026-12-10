package compiler

import (
	"context"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/johan/gradle-tools/internal/cache"
	"github.com/johan/gradle-tools/internal/project"
	"github.com/johan/gradle-tools/internal/resolver"
)

// Options configures incremental compilation.
type Options struct {
	Project        *project.Info
	OutputDirs     []string
	Classpath      []string
	Env            []string
	ForceBuildTool bool
	Verbose        bool
}

// Stats summarizes what an incremental compile step did.
type Stats struct {
	UsedBuildTool   bool
	CompiledFiles   int
	CopiedResources int
	Duration        time.Duration
}

// IncrementalCompile compiles modified Java sources and syncs modified resources.
// It uses direct javac when safe, or falls back to the build tool daemon when
// annotation processors (e.g. Lombok, MapStruct) are detected or ForceBuildTool is set.
func IncrementalCompile(ctx context.Context, opts Options) (Stats, error) {
	start := time.Now()
	var stats Stats

	if len(opts.OutputDirs) == 0 {
		stats.UsedBuildTool = true
		err := resolver.Compile(ctx, opts.Project, opts.Env, opts.Verbose)
		stats.Duration = time.Since(start)
		return stats, err
	}

	classesDir := opts.OutputDirs[0]
	resourcesDir := classesDir
	if len(opts.OutputDirs) > 1 && opts.OutputDirs[1] != "" {
		resourcesDir = opts.OutputDirs[1]
	}

	modifiedJava, err := FindModifiedJavaFiles(opts.Project.RootDir, classesDir)
	if err != nil {
		return stats, err
	}

	copied, err := SyncResources(opts.Project.RootDir, resourcesDir)
	if err != nil {
		return stats, err
	}
	stats.CopiedResources = copied

	if len(modifiedJava) == 0 {
		stats.Duration = time.Since(start)
		return stats, nil
	}

	if opts.ForceBuildTool || HasAnnotationProcessors(opts.Classpath) {
		stats.UsedBuildTool = true
		if err := resolver.Compile(ctx, opts.Project, opts.Env, opts.Verbose); err != nil {
			stats.Duration = time.Since(start)
			return stats, err
		}
		stats.CompiledFiles = len(modifiedJava)
		stats.Duration = time.Since(start)
		return stats, nil
	}

	if err := runDirectJavac(ctx, opts, classesDir, modifiedJava); err != nil {
		stats.Duration = time.Since(start)
		return stats, err
	}
	stats.CompiledFiles = len(modifiedJava)
	stats.Duration = time.Since(start)
	return stats, nil
}

// FindModifiedJavaFiles returns .java files in src/main/java that are newer than
// their corresponding .class file in classesDir (or missing a .class file).
func FindModifiedJavaFiles(projectDir, classesDir string) ([]string, error) {
	srcDir := filepath.Join(projectDir, "src", "main", "java")
	if _, err := os.Stat(srcDir); err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}

	var modified []string
	err := filepath.WalkDir(srcDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(d.Name(), ".java") {
			return err
		}
		rel, err := filepath.Rel(srcDir, path)
		if err != nil {
			return err
		}
		classRel := strings.TrimSuffix(rel, ".java") + ".class"
		classPath := filepath.Join(classesDir, classRel)

		srcInfo, err := d.Info()
		if err != nil {
			return err
		}
		clsInfo, err := os.Stat(classPath)
		if err != nil || srcInfo.ModTime().After(clsInfo.ModTime()) {
			modified = append(modified, path)
		}
		return nil
	})
	return modified, err
}

// SyncResources copies files from src/main/resources to resourcesDir when missing or newer.
func SyncResources(projectDir, resourcesDir string) (int, error) {
	srcRes := filepath.Join(projectDir, "src", "main", "resources")
	if _, err := os.Stat(srcRes); err != nil {
		if os.IsNotExist(err) {
			return 0, nil
		}
		return 0, err
	}

	copied := 0
	err := filepath.WalkDir(srcRes, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(srcRes, path)
		if err != nil {
			return err
		}
		dst := filepath.Join(resourcesDir, rel)
		srcInfo, err := d.Info()
		if err != nil {
			return err
		}
		dstInfo, err := os.Stat(dst)
		if err == nil && !srcInfo.ModTime().After(dstInfo.ModTime()) {
			return nil
		}
		if err := copyFile(path, dst); err != nil {
			return err
		}
		copied++
		return nil
	})
	return copied, err
}

// HasAnnotationProcessors reports whether the classpath contains code-generating
// annotation processors (such as Lombok, MapStruct, or QueryDSL) that require
// full build-tool processor configuration.
func HasAnnotationProcessors(classpath []string) bool {
	markers := []string{"lombok-", "mapstruct-processor", "querydsl-apt"}
	for _, entry := range classpath {
		base := strings.ToLower(filepath.Base(entry))
		for _, m := range markers {
			if strings.Contains(base, m) {
				return true
			}
		}
	}
	return false
}

// FindJavacBinary resolves javac from JAVA_HOME in env or PATH.
func FindJavacBinary(env []string) (string, error) {
	for _, entry := range env {
		if val, ok := strings.CutPrefix(entry, "JAVA_HOME="); ok && val != "" {
			candidate := filepath.Join(val, "bin", "javac")
			if st, err := os.Stat(candidate); err == nil && !st.IsDir() {
				return candidate, nil
			}
		}
	}
	p, err := exec.LookPath("javac")
	if err != nil {
		return "", fmt.Errorf("javac binary not found in JAVA_HOME or PATH: %w", err)
	}
	return p, nil
}

func runDirectJavac(ctx context.Context, opts Options, classesDir string, javaFiles []string) error {
	javacBin, err := FindJavacBinary(opts.Env)
	if err != nil {
		return err
	}

	if err := os.MkdirAll(classesDir, 0o755); err != nil {
		return fmt.Errorf("create classes dir: %w", err)
	}
	if err := os.MkdirAll(cache.Dir(opts.Project.RootDir), 0o755); err != nil {
		return fmt.Errorf("create .jrun dir: %w", err)
	}

	argfilePath := filepath.Join(cache.Dir(opts.Project.RootDir), "compile.argfile")
	joinedCP := strings.Join(opts.Classpath, string(os.PathListSeparator))
	escapedCP := strings.ReplaceAll(joinedCP, `\`, `\\`)
	escapedCP = strings.ReplaceAll(escapedCP, `"`, `\"`)

	var b strings.Builder
	fmt.Fprintf(&b, "-cp \"%s\"\n", escapedCP)
	fmt.Fprintf(&b, "-d \"%s\"\n", strings.ReplaceAll(classesDir, `"`, `\"`))
	for _, f := range javaFiles {
		fmt.Fprintf(&b, "\"%s\"\n", strings.ReplaceAll(f, `"`, `\"`))
	}
	if err := os.WriteFile(argfilePath, []byte(b.String()), 0o644); err != nil {
		return fmt.Errorf("write compile argfile: %w", err)
	}

	if opts.Verbose {
		fmt.Printf("[jrun] %s @%s (%d files)\n", javacBin, argfilePath, len(javaFiles))
	}

	cmd := exec.CommandContext(ctx, javacBin, "@"+argfilePath)
	cmd.Dir = opts.Project.RootDir
	cmd.Env = opts.Env
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

func copyFile(src, dst string) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer out.Close()

	if _, err := io.Copy(out, in); err != nil {
		return err
	}
	return out.Close()
}
