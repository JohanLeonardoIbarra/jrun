// Package client arranca el daemon y habla con él.
package client

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/JohanLeonardoIbarra/jrun/internal/assets"
)

const startTimeout = 30 * time.Second

// Request es una orden para el daemon (jrun.daemon.Request).
type Request struct {
	Cmd       string            `json:"cmd"`
	Root      string            `json:"root,omitempty"`
	Dir       string            `json:"dir,omitempty"`
	State     string            `json:"state,omitempty"`
	Build     string            `json:"build,omitempty"`
	File      string            `json:"file,omitempty"`
	Module    string            `json:"module,omitempty"`
	Main      string            `json:"main,omitempty"`
	Refresh   bool              `json:"refresh,omitempty"`
	JavaHome  string            `json:"javaHome,omitempty"`
	Env       map[string]string `json:"env,omitempty"`
	Dev       bool              `json:"dev,omitempty"`
	DebugPort int               `json:"debugPort,omitempty"`
	JVMArgs   []string          `json:"jvmArgs,omitempty"`
	AppArgs   []string          `json:"appArgs,omitempty"`
	Session   string            `json:"session,omitempty"`
	ID        string            `json:"id,omitempty"`
	OK        bool              `json:"ok,omitempty"`
	Text      string            `json:"text,omitempty"`
}

// Reply es cualquier mensaje del daemon.
type Reply struct {
	Type  string `json:"type"`
	OK    bool   `json:"ok"`
	Error string `json:"error"`
	Text  string `json:"text"`

	Verbose bool   `json:"verbose"`
	ID      string `json:"id"`

	NeedJava     int    `json:"needJava"`
	NeedJavaHome string `json:"needJavaHome"`

	Errors    []string `json:"errors"`
	Warnings  []string `json:"warnings"`
	Compiled  int      `json:"compiled"`
	Resources int      `json:"resources"`
	Full      bool     `json:"full"`
	Millis    int64    `json:"millis"`

	Session string          `json:"session"`
	Java    string          `json:"java"`
	Args    []string        `json:"args"`
	Cwd     string          `json:"cwd"`
	Main    string          `json:"main"`
	Watch   map[string]bool `json:"watch"`

	Action  string `json:"action"`
	Reason  string `json:"reason"`
	Classes int    `json:"classes"`

	Version       string   `json:"version"`
	PID           int      `json:"pid"`
	JavaHome      string   `json:"javaHome"`
	UptimeSeconds int64    `json:"uptimeSeconds"`
	MemoryMB      int64    `json:"memoryMb"`
	Projects      []string `json:"projects"`
	Apps          []string `json:"apps"`
}

// Home devuelve la carpeta privada de jrun.
func Home() (string, error) {
	if h := os.Getenv("JRUN_HOME"); h != "" {
		return filepath.Abs(h)
	}
	h, err := os.UserHomeDir()
	return filepath.Join(h, ".jrun"), err
}

// Conn es una conexión con el daemon. No admite llamadas simultáneas.
type Conn struct {
	c net.Conn
	r *bufio.Reader
	// Log recibe los mensajes de progreso.
	Log func(verbose bool, text string)
}

// Close cierra la conexión; el daemon libera las sesiones que abrió.
func (c *Conn) Close() error { return c.c.Close() }

// ErrLost indica que el daemon dejó de responder.
var ErrLost = errors.New("se perdió la conexión con el daemon")

// Call envía una orden y espera su resultado.
func (c *Conn) Call(req Request) (*Reply, error) {
	if err := c.Send(req); err != nil {
		return nil, err
	}
	for {
		rep, err := c.Read()
		if err != nil {
			return nil, err
		}
		switch rep.Type {
		case "log":
			if c.Log != nil {
				c.Log(rep.Verbose, rep.Text)
			}
		case "result":
			return rep, nil
		}
	}
}

// Send envía una orden sin esperar respuesta.
func (c *Conn) Send(req Request) error {
	data, err := json.Marshal(req)
	if err != nil {
		return err
	}
	if _, err := c.c.Write(append(data, '\n')); err != nil {
		return fmt.Errorf("%w: %v", ErrLost, err)
	}
	return nil
}

// Read espera el siguiente mensaje.
func (c *Conn) Read() (*Reply, error) {
	line, err := c.r.ReadBytes('\n')
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrLost, err)
	}
	var rep Reply
	if err := json.Unmarshal(line, &rep); err != nil {
		return nil, fmt.Errorf("respuesta inválida del daemon: %w", err)
	}
	return &rep, nil
}

func dial(socket string) (*Conn, error) {
	c, err := net.DialTimeout("unix", socket, 2*time.Second)
	if err != nil {
		return nil, err
	}
	return &Conn{c: c, r: bufio.NewReaderSize(c, 64<<10)}, nil
}

// Connect devuelve una conexión con el daemon del JDK indicado y lo arranca si hace falta.
func Connect(javaHome, version string) (*Conn, error) {
	home, err := Home()
	if err != nil {
		return nil, err
	}
	jars, id, err := assets.Extract(home)
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(home, "d")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	sum := sha256.Sum256([]byte(id + "\n" + javaHome + "\n" + os.Getenv("JRUN_DAEMON_OPTS")))
	base := filepath.Join(dir, hex.EncodeToString(sum[:6]))
	socket := base + ".sock"
	// macOS limita la ruta de un socket Unix a 104 bytes.
	if len(socket) > 100 {
		return nil, fmt.Errorf("la ruta %s es demasiado larga para un socket; define JRUN_HOME con una más corta", socket)
	}
	if c, err := dial(socket); err == nil {
		return c, nil
	}

	lock, err := os.OpenFile(base+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return nil, err
	}
	// Otro cliente pudo arrancarlo mientras se esperaba el cerrojo.
	if c, err := dial(socket); err == nil {
		return c, nil
	}
	_ = os.Remove(socket)
	return start(javaHome, jars, version, base)
}

func start(javaHome, jars, version, base string) (*Conn, error) {
	log, err := os.Create(base + ".log")
	if err != nil {
		return nil, err
	}
	defer log.Close()
	args := []string{
		// G1 recolecta en paralelo, necesario con varios javac a la vez, y devuelve al sistema la memoria que sobra.
		"-XX:+UseG1GC", "-XX:MaxGCPauseMillis=1000", "-Xms128m", "-Xmx2g", "-Xss2m",
		// Java 19+: el daemon guarda sus propias clases para arrancar antes. Las demás versiones lo ignoran.
		"-XX:+IgnoreUnrecognizedVMOptions", "-XX:+AutoCreateSharedArchive", "-XX:SharedArchiveFile=" + base + ".jsa",
		"-Xlog:cds=off", "-Xlog:cds+dynamic=off",
	}
	// Por ejemplo, JRUN_DAEMON_OPTS=-Xmx6g para proyectos muy grandes.
	args = append(args, strings.Fields(os.Getenv("JRUN_DAEMON_OPTS"))...)
	args = append(args, "-cp", filepath.Join(jars, "daemon.jar"), "jrun.daemon.Main", base+".sock", jars, version)
	cmd := exec.Command(filepath.Join(javaHome, "bin", "java"), args...)
	cmd.Dir = filepath.Dir(base)
	cmd.Stdout, cmd.Stderr = log, log
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("no se pudo arrancar el daemon: %w", err)
	}
	exited := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(exited)
	}()
	deadline := time.After(startTimeout)
	for {
		if c, err := dial(base + ".sock"); err == nil {
			return c, nil
		}
		select {
		case <-exited:
			out, _ := os.ReadFile(base + ".log")
			return nil, fmt.Errorf("el daemon terminó al arrancar:\n%s", out)
		case <-deadline:
			_ = cmd.Process.Kill()
			return nil, fmt.Errorf("el daemon no arrancó en %s; mira %s.log", startTimeout, base)
		case <-time.After(5 * time.Millisecond):
		}
	}
}

// Running conecta con todos los daemons activos y borra los sockets abandonados.
func Running() ([]*Conn, error) {
	home, err := Home()
	if err != nil {
		return nil, err
	}
	sockets, err := filepath.Glob(filepath.Join(home, "d", "*.sock"))
	if err != nil {
		return nil, err
	}
	var out []*Conn
	for _, s := range sockets {
		if c, err := dial(s); err == nil {
			out = append(out, c)
		} else if errors.Is(err, syscall.ECONNREFUSED) {
			_ = os.Remove(s)
		}
	}
	return out, nil
}
