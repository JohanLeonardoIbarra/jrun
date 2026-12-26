package cmd

import (
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/JohanLeonardoIbarra/jrun/internal/client"
	"github.com/JohanLeonardoIbarra/jrun/internal/jdk"
	"github.com/JohanLeonardoIbarra/jrun/internal/project"
)

func init() {
	rootCmd.AddCommand(
		&cobra.Command{Use: "status", Short: "Muestra los daemons activos", Args: cobra.NoArgs,
			RunE: func(*cobra.Command, []string) error { return status() }},
		&cobra.Command{Use: "stop", Short: "Detiene los daemons", Args: cobra.NoArgs,
			RunE: func(*cobra.Command, []string) error { return stop() }},
		&cobra.Command{Use: "clean", Short: "Borra .jrun y lo que jrun dejó en target", Args: cobra.NoArgs,
			RunE: func(*cobra.Command, []string) error { return clean() }},
		&cobra.Command{Use: "doctor", Short: "Revisa el JDK, el proyecto y el entorno", Args: cobra.NoArgs,
			RunE: func(*cobra.Command, []string) error { return doctor() }},
	)
}

func detect() (*project.Info, error) {
	home, err := client.Home()
	if err != nil {
		return nil, err
	}
	return project.Detect(flagDir, "", home)
}

func closeAll(conns []*client.Conn) {
	for _, c := range conns {
		_ = c.Close()
	}
}

func status() error {
	conns, err := client.Running()
	if err != nil {
		return err
	}
	defer closeAll(conns)
	if len(conns) == 0 {
		fmt.Println("No hay daemons activos.")
	}
	for _, c := range conns {
		s, err := c.Call(client.Request{Cmd: "status"})
		if err != nil {
			continue
		}
		fmt.Printf("daemon %d  Java %s  jrun %s  %d MB  activo %s\n", s.PID, s.Java, s.Version, s.MemoryMB,
			time.Duration(s.UptimeSeconds)*time.Second)
		for _, p := range s.Projects {
			running := ""
			for _, a := range s.Apps {
				if a == p {
					running = "  (en ejecución)"
				}
			}
			fmt.Printf("  %s%s\n", p, running)
		}
	}
	return nil
}

func stop() error {
	conns, err := client.Running()
	if err != nil {
		return err
	}
	defer closeAll(conns)
	for _, c := range conns {
		if _, err := c.Call(client.Request{Cmd: "shutdown"}); err != nil {
			return err
		}
	}
	say("%s", strings.Replace(count(len(conns), "daemon")+" detenidos", "1 daemon detenidos", "1 daemon detenido", 1))
	return nil
}

func clean() error {
	info, err := detect()
	if err != nil {
		return err
	}
	conns, err := client.Running()
	if err != nil {
		return err
	}
	defer closeAll(conns)
	for _, c := range conns {
		_, _ = c.Call(client.Request{Cmd: "forget", Root: info.Root})
	}
	n, err := project.Clean(info)
	if err != nil {
		return err
	}
	say("borrado %s y %s de target", info.State, count(n, "archivo"))
	return nil
}

func doctor() error {
	info, err := detect()
	if err != nil {
		return err
	}
	fmt.Printf("Proyecto  %s (%s)\n", info.Root, info.Build)
	selected, selErr := jdk.ForProject(info.Root)
	if selErr != nil {
		fmt.Printf("JDK       %s %v\n", red("✗"), selErr)
	} else {
		fmt.Printf("JDK       Java %s, %s (%s)\n", selected.Full, selected.Home, selected.Source)
	}
	fmt.Println("Instalados:")
	listJDKs()
	if _, err := jdk.AtLeast(jdk.MinDaemon); err != nil {
		fmt.Printf("%s %v\n", red("✗"), err)
		selErr = err
	}
	if strings.HasPrefix(info.Root, "/mnt/") && onWSL() {
		fmt.Printf("%s El proyecto está en el disco de Windows: leer archivos desde WSL es mucho más lento y los\n"+
			"  avisos de cambios pueden no llegar. Muévelo al disco de Linux, por ejemplo a ~/proyectos.\n", yellow("!"))
	}
	if selErr != nil {
		return exitError(1)
	}
	return nil
}

func onWSL() bool {
	b, err := os.ReadFile("/proc/version")
	return err == nil && strings.Contains(strings.ToLower(string(b)), "microsoft")
}
