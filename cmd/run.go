package cmd

import (
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/JohanLeonardoIbarra/jrun/internal/client"
	"github.com/JohanLeonardoIbarra/jrun/internal/launch"
)

func init() {
	var o options
	c := &cobra.Command{
		Use:   "run [Archivo.java] [-- argumentos]",
		Short: "Compila lo que cambió y ejecuta la app",
		RunE: func(c *cobra.Command, args []string) error {
			file, app := splitArgs(c, args)
			e, err := newEngine(file, o)
			if err != nil {
				return err
			}
			defer func() { _ = e.conn.Close() }()
			rep, err := e.call("launch", func(r *client.Request) { r.AppArgs = app })
			if err != nil {
				return err
			}
			if !report(rep) {
				return exitError(1)
			}
			if o.dryRun {
				fmt.Println(commandLine(rep))
				return nil
			}
			return run(rep)
		},
	}
	o.register(c, true)
	c.Flags().BoolVar(&o.dryRun, "dry-run", false, "muestra el comando java sin ejecutarlo")
	rootCmd.AddCommand(c)
}

func run(rep *client.Reply) error {
	signals := make(chan os.Signal, 4)
	signal.Notify(signals, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	defer signal.Stop(signals)
	p, err := start(rep)
	if err != nil {
		return err
	}
	for {
		select {
		case s := <-signals:
			p.Signal(s)
		case <-p.Done():
			if p.Code() != 0 {
				return exitError(p.Code())
			}
			return nil
		}
	}
}

func start(rep *client.Reply) (*launch.Process, error) {
	if flagVerbose {
		say("%s", commandLine(rep))
	}
	return launch.Start(rep.Java, rep.Args, rep.Cwd)
}

func commandLine(rep *client.Reply) string {
	parts := []string{quote(rep.Java)}
	for _, a := range rep.Args {
		parts = append(parts, quote(a))
	}
	return strings.Join(parts, " ")
}

func quote(s string) string {
	if s != "" && !strings.ContainsAny(s, " \t\n\"'\\$`*?[]{}()<>|&;#~!") {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
