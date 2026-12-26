package cmd

import (
	"context"
	"fmt"
	"os/signal"
	"strconv"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/JohanLeonardoIbarra/jrun/internal/jdk"
)

func init() {
	c := &cobra.Command{Use: "jdk", Short: "Lista o instala JDK"}
	c.AddCommand(
		&cobra.Command{Use: "list", Short: "Muestra los JDK instalados", Args: cobra.NoArgs,
			RunE: func(*cobra.Command, []string) error {
				listJDKs()
				return nil
			}},
		&cobra.Command{Use: "install [versión]", Short: "Instala Eclipse Temurin en ~/.jdks (por defecto, la última LTS)",
			Example: "  jrun jdk install\n  jrun jdk install 21", Args: cobra.MaximumNArgs(1),
			RunE: func(_ *cobra.Command, args []string) error { return installJDK(args) }},
	)
	rootCmd.AddCommand(c)
}

func listJDKs() {
	for _, j := range jdk.All() {
		fmt.Printf("  %-3d %-14s %s\n", j.Version, j.Full, j.Home)
	}
}

func installJDK(args []string) error {
	// Con Ctrl+C se borra la descarga a medias.
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	version := 0
	var err error
	if len(args) > 0 && args[0] != "lts" {
		if version, err = strconv.Atoi(args[0]); err != nil || version < 8 {
			return fmt.Errorf("versión no válida: %q. Usa solo el número principal, por ejemplo 21", args[0])
		}
	} else if version, err = jdk.LatestLTS(ctx); err != nil {
		return err
	}
	j, err := jdk.Install(ctx, version, say)
	if err != nil {
		return err
	}
	say("Java %s en %s", j.Full, j.Home)
	return nil
}
