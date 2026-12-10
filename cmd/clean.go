package cmd

import (
	"fmt"
	"path/filepath"

	"github.com/johan/gradle-tools/internal/cache"
	"github.com/spf13/cobra"
)

var cleanCmd = &cobra.Command{
	Use:   "clean",
	Short: "Remove cached classpath and metadata (.jrun/) for the project",
	RunE: func(cmd *cobra.Command, args []string) error {
		absDir, err := filepath.Abs(flagDir)
		if err != nil {
			return err
		}
		if err := cache.Clear(absDir); err != nil {
			return err
		}
		fmt.Printf("Cleared jrun cache in %s\n", cache.Dir(absDir))
		return nil
	},
}

func init() {
	rootCmd.AddCommand(cleanCmd)
}
