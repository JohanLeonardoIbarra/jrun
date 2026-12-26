package cmd

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/JohanLeonardoIbarra/jrun/internal/client"
	"github.com/JohanLeonardoIbarra/jrun/internal/jdk"
	"github.com/JohanLeonardoIbarra/jrun/internal/project"
	"github.com/JohanLeonardoIbarra/jrun/internal/sdkman"
)

type options struct {
	main, module string
	jvmArgs      []string
	debug        int
	refresh      bool
	dryRun       bool
}

func (o *options) register(c *cobra.Command, launch bool) {
	f := c.Flags()
	f.StringVar(&o.module, "module", "", "módulo que se compila o ejecuta")
	f.BoolVar(&o.refresh, "refresh", false, "vuelve a importar el proyecto y recompila todo")
	if launch {
		f.StringVar(&o.main, "main", "", "clase principal")
		f.StringArrayVar(&o.jvmArgs, "jvm-arg", nil, "argumento para la JVM (se puede repetir)")
		f.IntVar(&o.debug, "debug", 0, "abre el puerto de depuración (5005 si no se indica otro)")
		f.Lookup("debug").NoOptDefVal = "5005"
	}
}

// engine es la conexión con el daemon adecuado para un proyecto.
type engine struct {
	conn    *client.Conn
	info    *project.Info
	project jdk.JDK
	daemon  jdk.JDK
	base    client.Request
}

// jdkChoice recuerda el JDK que pidió el proyecto para no volver a preguntarlo en cada ejecución.
type jdkChoice struct {
	Selected, Project, Daemon string
}

func newEngine(file string, o options) (*engine, error) {
	home, err := client.Home()
	if err != nil {
		return nil, err
	}
	info, err := project.Detect(flagDir, file, home)
	if err != nil {
		return nil, err
	}
	e := &engine{info: info}
	if e.project, err = jdk.ForProject(info.Root); err != nil {
		return nil, err
	}
	selected := e.project
	e.daemon = e.project
	if e.daemon.Version < jdk.MinDaemon {
		if e.daemon, err = jdk.AtLeast(jdk.MinDaemon); err != nil {
			return nil, fmt.Errorf("el proyecto usa Java %d, y para el daemon %w", e.project.Version, err)
		}
	}
	var saved jdkChoice
	if data, err := os.ReadFile(e.choiceFile()); err == nil && json.Unmarshal(data, &saved) == nil && saved.Selected == selected.Home && !o.refresh {
		if p, ok := jdk.Load(saved.Project, "proyecto"); ok {
			if d, ok := jdk.Load(saved.Daemon, "proyecto"); ok {
				e.project, e.daemon = p, d
			}
		}
	}
	e.base = client.Request{
		Root: info.Root, Dir: info.Dir, State: info.State, Build: info.Build, File: info.File,
		Module: o.module, Main: o.main, JVMArgs: o.jvmArgs, DebugPort: o.debug, Refresh: o.refresh,
		Env: environment(info.Root),
	}
	return e, e.connect()
}

func (e *engine) choiceFile() string { return filepath.Join(e.info.State, "jdk.json") }

func (e *engine) connect() error {
	if e.conn != nil {
		_ = e.conn.Close()
	}
	c, err := client.Connect(e.daemon.Home, Version)
	if err != nil {
		return err
	}
	c.Log = func(verbose bool, text string) {
		if !verbose {
			say("%s", text)
		} else if flagVerbose {
			fmt.Fprintln(os.Stderr, text)
		}
	}
	e.conn = c
	return nil
}

// call completa la orden con los datos del proyecto y cambia de daemon si el proyecto pide otro JDK.
func (e *engine) call(cmd string, edit func(*client.Request)) (*client.Reply, error) {
	for attempt := 0; ; attempt++ {
		req := e.base
		req.Cmd = cmd
		req.JavaHome = e.project.Home
		if edit != nil {
			edit(&req)
		}
		rep, err := e.conn.Call(req)
		if err != nil {
			return nil, err
		}
		e.base.Refresh = false
		if rep.NeedJava > 0 && attempt == 0 {
			if err := e.switchJDK(rep); err != nil {
				return nil, err
			}
			continue
		}
		if rep.Error != "" {
			return nil, errors.New(rep.Error)
		}
		return rep, nil
	}
}

func (e *engine) switchJDK(rep *client.Reply) error {
	selected, err := jdk.ForProject(e.info.Root)
	if err != nil {
		return err
	}
	next, ok := jdk.Load(rep.NeedJavaHome, "toolchain")
	if !ok {
		if next, err = jdk.AtLeast(rep.NeedJava); err != nil {
			return fmt.Errorf("el proyecto pide Java %d: %w", rep.NeedJava, err)
		}
		e.project = next
	}
	e.daemon = next
	say("el proyecto pide Java %d; se usa %s", rep.NeedJava, next.Home)
	data, _ := json.Marshal(jdkChoice{selected.Home, e.project.Home, e.daemon.Home})
	_ = os.WriteFile(e.choiceFile(), data, 0o644)
	return e.connect()
}

// environment es el entorno para Gradle/Maven, con las versiones de .sdkmanrc delante en el PATH.
func environment(root string) map[string]string {
	env := map[string]string{}
	for _, kv := range os.Environ() {
		if k, v, ok := strings.Cut(kv, "="); ok {
			env[k] = v
		}
	}
	rc, _ := sdkman.ParseRC(root)
	for _, tool := range []string{"gradle", "maven"} {
		dir, ok := "", false
		if v := rc[tool]; v != "" {
			dir, ok = sdkman.Find(tool, v)
		} else {
			dir, ok = sdkman.Current(tool)
		}
		if ok {
			env["PATH"] = filepath.Join(dir, "bin") + string(os.PathListSeparator) + env["PATH"]
		}
	}
	return env
}

// report muestra el resultado de compilar. Devuelve false si hubo errores.
func report(rep *client.Reply) bool {
	if flagVerbose {
		for _, w := range rep.Warnings {
			fmt.Fprintln(os.Stderr, yellow("aviso: ")+w)
		}
	}
	if rep.OK {
		if rep.Compiled > 0 {
			say("compilado: %s, %d ms", count(rep.Compiled, "archivo"), rep.Millis)
		}
		return true
	}
	for _, e := range rep.Errors {
		fmt.Fprintln(os.Stderr, red("error: ")+e)
	}
	say("%s: %s", red("no compila"), count(len(rep.Errors), "error"))
	return false
}

func count(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	if strings.HasSuffix(noun, "r") {
		return fmt.Sprintf("%d %ses", n, noun)
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

// splitArgs separa el archivo .java opcional de los argumentos de la app.
func splitArgs(c *cobra.Command, args []string) (file string, app []string) {
	if len(args) > 0 && c.ArgsLenAtDash() != 0 && strings.HasSuffix(args[0], ".java") {
		return args[0], args[1:]
	}
	return "", args
}
