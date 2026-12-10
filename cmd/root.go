package cmd

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"
)

var (
	// Version is set at build time via -ldflags.
	Version = "dev"

	flagDir     string
	flagVerbose bool
)

var rootCmd = &cobra.Command{
	Use:     "jrun",
	Version: Version,
	Short:   "Fast terminal runner for Java/Spring projects (Gradle & Maven) with SDKMAN! support",
	Long: `jrun brings IntelliJ-like fast execution to the terminal without a GUI.
It integrates with SDKMAN! to manage JDK, Gradle, and Maven versions per project,
caches classpaths, and launches the JVM directly with fast-startup optimizations.`,
}

// Execute runs the root Cobra command.
func Execute() {
	if err := rootCmd.Execute(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func init() {
	rootCmd.PersistentFlags().StringVarP(&flagDir, "dir", "C", ".", "Project directory")
	rootCmd.PersistentFlags().BoolVarP(&flagVerbose, "verbose", "v", false, "Enable verbose output")
}
