// Package launch ejecuta la JVM de la app como proceso hijo.
package launch

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"syscall"
	"time"
)

// Process es una app en marcha.
type Process struct {
	cmd  *exec.Cmd
	done chan struct{}
	code int
}

// Start lanza la app con la misma terminal que jrun.
func Start(java string, args []string, dir string) (*Process, error) {
	cmd := exec.Command(java, args...)
	cmd.Dir = dir
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("no se pudo ejecutar java: %w", err)
	}
	p := &Process{cmd: cmd, done: make(chan struct{})}
	go func() {
		err := cmd.Wait()
		p.code = exitCode(cmd, err)
		close(p.done)
	}()
	return p, nil
}

func exitCode(cmd *exec.Cmd, err error) int {
	if st, ok := cmd.ProcessState.Sys().(syscall.WaitStatus); ok && st.Signaled() {
		return 128 + int(st.Signal())
	}
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		return 1
	}
	return cmd.ProcessState.ExitCode()
}

// Done se cierra cuando la app termina.
func (p *Process) Done() <-chan struct{} { return p.done }

// Code es el código de salida; solo vale después de Done.
func (p *Process) Code() int { return p.code }

// Signal reenvía una señal a la app.
func (p *Process) Signal(s os.Signal) { _ = p.cmd.Process.Signal(s) }

// Stop pide a la app que termine y la mata si no lo hace a tiempo.
func (p *Process) Stop(timeout time.Duration) {
	p.Signal(syscall.SIGTERM)
	select {
	case <-p.done:
	case <-time.After(timeout):
		_ = p.cmd.Process.Kill()
		<-p.done
	}
}
