package cmd

import (
	"fmt"
	"os/exec"
	"strings"

	"github.com/johan/gradle-tools/internal/project"
	"github.com/johan/gradle-tools/internal/sdkman"
	"github.com/spf13/cobra"
)

var doctorCmd = &cobra.Command{
	Use:   "doctor",
	Short: "Check SDKMAN!, installed JDKs/build tools, and current project configuration",
	RunE: func(cmd *cobra.Command, args []string) error {
		mgr, err := sdkman.NewManager()
		if err != nil {
			return err
		}

		fmt.Println("=== SDKMAN! ===")
		fmt.Printf("SDKMAN_DIR : %s\n", mgr.RootDir)
		if mgr.IsInstalled() {
			fmt.Println("Status     : OK (sdkman-init.sh found)")
		} else {
			fmt.Println("Status     : NOT FOUND (install from https://sdkman.io)")
		}

		fmt.Println("\n=== SDKMAN! Candidates ===")
		for _, tool := range sdkman.SupportedTools {
			candidates, err := mgr.ListCandidates(tool)
			if err != nil {
				fmt.Printf("%-7s: error: %v\n", tool, err)
				continue
			}
			if len(candidates) == 0 {
				fmt.Printf("%-7s: (none installed in SDKMAN)\n", tool)
				continue
			}
			var labels []string
			for _, c := range candidates {
				if c.IsCurrent {
					labels = append(labels, c.Version+" [current]")
				} else {
					labels = append(labels, c.Version)
				}
			}
			fmt.Printf("%-7s: %s\n", tool, strings.Join(labels, ", "))
		}

		fmt.Println("\n=== System PATH Binaries ===")
		for _, bin := range []string{"java", "javac", "gradle", "mvn"} {
			p, err := exec.LookPath(bin)
			if err != nil {
				fmt.Printf("%-7s: not in PATH\n", bin)
			} else {
				fmt.Printf("%-7s: %s\n", bin, p)
			}
		}

		fmt.Println("\n=== Project Detection ===")
		info, err := project.Detect(flagDir, mgr)
		if err != nil {
			return err
		}
		fmt.Printf("Directory   : %s\n", info.RootDir)
		fmt.Printf("Build system: %s\n", info.BuildSystem)
		if info.BuildFile != "" {
			fmt.Printf("Build file  : %s\n", info.BuildFile)
		}
		if info.WrapperPath != "" {
			fmt.Printf("Wrapper     : %s\n", info.WrapperPath)
		}
		fmt.Printf(".sdkmanrc   : %v\n", info.HasSdkmanrc)

		for _, tool := range sdkman.SupportedTools {
			req := info.Tools[tool]
			switch {
			case req.Resolved:
				fmt.Printf("  %-6s -> %s (source: %s, path: %s)\n", tool, req.Candidate.Version, req.Source, req.Candidate.Path)
			case req.Missing:
				fmt.Printf("  %-6s -> %s (MISSING in SDKMAN! Run: jrun sdk install %s %s)\n", tool, req.RequestedVersion, tool, req.RequestedVersion)
			default:
				fmt.Printf("  %-6s -> (not configured)\n", tool)
			}
		}

		return nil
	},
}

func init() {
	rootCmd.AddCommand(doctorCmd)
}
