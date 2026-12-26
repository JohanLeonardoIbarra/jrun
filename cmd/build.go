package cmd

import (
	"github.com/spf13/cobra"

	"github.com/JohanLeonardoIbarra/jrun/internal/client"
)

func init() {
	var o options
	c := &cobra.Command{
		Use:   "build",
		Short: "Compila lo que cambió sin ejecutar nada",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			e, err := newEngine("", o)
			if err != nil {
				return err
			}
			defer func() { _ = e.conn.Close() }()
			rep, err := e.call("build", nil)
			if err != nil {
				return err
			}
			if !report(rep) {
				return exitError(1)
			}
			if rep.Compiled == 0 {
				say("sin cambios, %d ms", rep.Millis)
			}
			return nil
		},
	}
	o.register(c, false)
	rootCmd.AddCommand(c)

	rootCmd.AddCommand(&cobra.Command{
		Use:   "reload",
		Short: "Pide al 'jrun dev' de este proyecto que aplique los cambios",
		Args:  cobra.NoArgs,
		RunE:  func(*cobra.Command, []string) error { return reload() },
	})
}

func reload() error {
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
		rep, err := c.Call(client.Request{Cmd: "trigger", Root: info.Root})
		if err != nil || rep.Error != "" {
			continue
		}
		say("%s", rep.Text)
		if !rep.OK {
			return exitError(1)
		}
		return nil
	}
	say("no hay ningún 'jrun dev' activo para %s", info.Root)
	return exitError(1)
}
