// Package cmd define los comandos de jrun.
package cmd

import (
	"errors"
	"fmt"
	"os"

	"github.com/spf13/cobra"
)

// Version se fija al compilar con -ldflags.
var Version = "dev"

var (
	flagDir     string
	flagVerbose bool
)

var rootCmd = &cobra.Command{
	Use:     "jrun",
	Version: Version,
	Short:   "Compila y ejecuta proyectos Java con la rapidez de un IDE, desde la terminal",
	Long: `jrun mantiene en segundo plano un daemon con javac caliente y el estado del proyecto
en memoria. Gradle y Maven solo se usan para leer el proyecto; compilar, ejecutar y
recargar cambios lo hace jrun.`,
	SilenceUsage:  true,
	SilenceErrors: true,
}

// exitError termina con un código concreto sin imprimir nada más.
type exitError int

func (e exitError) Error() string { return fmt.Sprintf("código de salida %d", int(e)) }

// Execute ejecuta el comando pedido.
func Execute() {
	err := rootCmd.Execute()
	var code exitError
	switch {
	case errors.As(err, &code):
		os.Exit(int(code))
	case err != nil:
		say("%s %v", red("error:"), err)
		os.Exit(1)
	}
}

func init() {
	rootCmd.PersistentFlags().StringVarP(&flagDir, "dir", "C", ".", "carpeta del proyecto")
	rootCmd.PersistentFlags().BoolVarP(&flagVerbose, "verbose", "v", false, "muestra la salida de Gradle/Maven, avisos de javac y el comando java")
}

// say escribe en stderr: stdout queda solo para la app.
func say(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "[jrun] "+format+"\n", args...)
}

var color = func() bool {
	st, err := os.Stderr.Stat()
	return err == nil && st.Mode()&os.ModeCharDevice != 0 && os.Getenv("NO_COLOR") == ""
}()

func paint(code, s string) string {
	if !color {
		return s
	}
	return "\x1b[" + code + "m" + s + "\x1b[0m"
}

func red(s string) string    { return paint("31", s) }
func green(s string) string  { return paint("32", s) }
func yellow(s string) string { return paint("33", s) }
