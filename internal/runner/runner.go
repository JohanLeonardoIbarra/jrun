package runner

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/johan/gradle-tools/internal/cache"
)

// Options configures a direct JVM launch.
type Options struct {
	ProjectDir  string
	MainClass   string
	Classpath   []string
	JVMArgs     []string
	AppArgs     []string
	FastStartup bool
	DryRun      bool
	Verbose     bool
	Env         []string
}

// WriteArgfile writes the classpath into <projectDir>/.jrun/run.argfile.
func WriteArgfile(projectDir string, classpath []string) (string, error) {
	if err := os.MkdirAll(cache.Dir(projectDir), 0o755); err != nil {
		return "", fmt.Errorf("create .jrun dir: %w", err)
	}
	argfilePath := filepath.Join(cache.Dir(projectDir), "run.argfile")
	joined := strings.Join(classpath, string(os.PathListSeparator))
	escaped := strings.ReplaceAll(joined, `\`, `\\`)
	escaped = strings.ReplaceAll(escaped, `"`, `\"`)
	content := fmt.Sprintf("-cp \"%s\"\n", escaped)

	if err := os.WriteFile(argfilePath, []byte(content), 0o644); err != nil {
		return "", fmt.Errorf("write argfile: %w", err)
	}
	return argfilePath, nil
}

// FindJavaBinary resolves the java executable from JAVA_HOME in env or PATH.
func FindJavaBinary(env []string) (string, error) {
	for _, entry := range env {
		if val, ok := strings.CutPrefix(entry, "JAVA_HOME="); ok && val != "" {
			candidate := filepath.Join(val, "bin", "java")
			if st, err := os.Stat(candidate); err == nil && !st.IsDir() {
				return candidate, nil
			}
		}
	}
	p, err := exec.LookPath("java")
	if err != nil {
		return "", fmt.Errorf("java binary not found in JAVA_HOME or PATH: %w", err)
	}
	return p, nil
}

// BuildArgs constructs the full argument slice for the java process.
func BuildArgs(argfilePath string, opts Options) []string {
	var args []string
	args = append(args, "@"+argfilePath)
	if opts.FastStartup {
		args = append(args, "-XX:TieredStopAtLevel=1")
	}
	args = append(args, opts.JVMArgs...)
	args = append(args, opts.MainClass)
	args = append(args, opts.AppArgs...)
	return args
}

// Process represents a running JVM child process managed by jrun.
type Process struct {
	cmd  *exec.Cmd
	done chan error
}

// Start launches the JVM asynchronously and returns a Process handle.
func Start(ctx context.Context, opts Options) (*Process, error) {
	if opts.MainClass == "" {
		return nil, fmt.Errorf("main class is empty; specify --main <fqcn>")
	}
	if len(opts.Classpath) == 0 {
		return nil, fmt.Errorf("classpath is empty")
	}

	javaBin, err := FindJavaBinary(opts.Env)
	if err != nil {
		return nil, err
	}

	argfilePath, err := WriteArgfile(opts.ProjectDir, opts.Classpath)
	if err != nil {
		return nil, err
	}

	args := BuildArgs(argfilePath, opts)
	if opts.DryRun || opts.Verbose {
		fmt.Printf("[jrun] %s %s\n", javaBin, strings.Join(args, " "))
		if opts.DryRun {
			return nil, nil
		}
	}

	cmd := exec.CommandContext(ctx, javaBin, args...)
	cmd.Dir = opts.ProjectDir
	cmd.Env = opts.Env
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr

	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start java: %w", err)
	}

	p := &Process{
		cmd:  cmd,
		done: make(chan error, 1),
	}
	go func() {
		p.done <- cmd.Wait()
	}()
	return p, nil
}

// Done returns a channel that receives the process exit error once.
func (p *Process) Done() <-chan error {
	return p.done
}

// Signal forwards an OS signal to the child process.
func (p *Process) Signal(sig os.Signal) {
	if p != nil && p.cmd != nil && p.cmd.Process != nil {
		_ = p.cmd.Process.Signal(sig)
	}
}

// Stop gracefully terminates the JVM (SIGINT, then SIGKILL after timeout).
func (p *Process) Stop(timeout time.Duration) {
	if p == nil || p.cmd == nil || p.cmd.Process == nil {
		return
	}
	_ = p.cmd.Process.Signal(syscall.SIGINT)
	select {
	case <-p.done:
		return
	case <-time.After(timeout):
		_ = p.cmd.Process.Kill()
		<-p.done
	}
}

// Run launches the JVM directly using the cached classpath argfile and waits for exit.
func Run(ctx context.Context, opts Options) error {
	p, err := Start(ctx, opts)
	if err != nil || p == nil {
		return err
	}

	sigCh := make(chan os.Signal, 2)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	defer signal.Stop(sigCh)

	for {
		select {
		case sig := <-sigCh:
			p.Signal(sig)
		case err := <-p.Done():
			return err
		}
	}
}
