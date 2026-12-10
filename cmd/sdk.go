package cmd

import (
	"fmt"
	"os"
	"strings"

	"github.com/johan/gradle-tools/internal/project"
	"github.com/johan/gradle-tools/internal/sdkman"
	"github.com/spf13/cobra"
)

var sdkCmd = &cobra.Command{
	Use:   "sdk",
	Short: "Manage JDK, Gradle, and Maven versions via SDKMAN!",
}

var sdkListCmd = &cobra.Command{
	Use:   "list [java|gradle|maven]",
	Short: "List installed SDKMAN candidates",
	Args:  cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		mgr, err := sdkman.NewManager()
		if err != nil {
			return err
		}
		if !mgr.IsInstalled() {
			return fmt.Errorf("sdkman not found at %s", mgr.RootDir)
		}

		tools := sdkman.SupportedTools
		if len(args) == 1 {
			tools = []string{args[0]}
		}

		for _, tool := range tools {
			candidates, err := mgr.ListCandidates(tool)
			if err != nil {
				return err
			}
			fmt.Printf("%s:\n", tool)
			if len(candidates) == 0 {
				fmt.Println("  (none)")
				continue
			}
			for _, c := range candidates {
				marker := "  "
				if c.IsCurrent {
					marker = "* "
				}
				fmt.Printf("  %s%s (%s)\n", marker, c.Version, c.Path)
			}
		}
		return nil
	},
}

var sdkEnvCmd = &cobra.Command{
	Use:   "env",
	Short: "Print resolved environment variables for the current project",
	RunE: func(cmd *cobra.Command, args []string) error {
		mgr, err := sdkman.NewManager()
		if err != nil {
			return err
		}
		info, err := project.Detect(flagDir, mgr)
		if err != nil {
			return err
		}

		selected := info.SelectedCandidates()
		env := sdkman.BuildEnv(os.Environ(), selected)
		for _, entry := range env {
			if strings.HasPrefix(entry, "JAVA_HOME=") ||
				strings.HasPrefix(entry, "GRADLE_HOME=") ||
				strings.HasPrefix(entry, "MAVEN_HOME=") ||
				strings.HasPrefix(entry, "PATH=") {
				fmt.Println(entry)
			}
		}
		return nil
	},
}

var sdkInstallCmd = &cobra.Command{
	Use:   "install <tool> <version>",
	Short: "Install a tool version using SDKMAN! (e.g. jrun sdk install java 21.0.5-tem)",
	Args:  cobra.ExactArgs(2),
	RunE: func(cmd *cobra.Command, args []string) error {
		mgr, err := sdkman.NewManager()
		if err != nil {
			return err
		}
		return mgr.Install(cmd.Context(), args[0], args[1])
	},
}

func init() {
	sdkCmd.AddCommand(sdkListCmd, sdkEnvCmd, sdkInstallCmd)
	rootCmd.AddCommand(sdkCmd)
}
