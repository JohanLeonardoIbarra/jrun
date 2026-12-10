package cmd

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/johan/gradle-tools/internal/compiler"
	"github.com/johan/gradle-tools/internal/runner"
	"github.com/johan/gradle-tools/internal/watcher"
	"github.com/spf13/cobra"
)

var flagForceBuildTool bool

var watchCmd = &cobra.Command{
	Use:   "watch [-- app-args...]",
	Short: "Watch source/resource files, compile incrementally, and restart the JVM automatically",
	RunE: func(cmd *cobra.Command, args []string) error {
		ctx, cancel := context.WithCancel(cmd.Context())
		defer cancel()

		prep, err := prepareProjectState(cmd, flagRefresh, flagForceBuildTool)
		if err != nil {
			return err
		}

		mainClassFor := func(p *preparedProject) string {
			if flagMainClass != "" {
				return flagMainClass
			}
			return p.State.MainClass
		}

		var mu sync.Mutex
		var proc *runner.Process

		startProc := func(p *preparedProject) error {
			pr, err := runner.Start(ctx, runner.Options{
				ProjectDir:  p.Info.RootDir,
				MainClass:   mainClassFor(p),
				Classpath:   p.State.Classpath,
				JVMArgs:     flagJVMArgs,
				AppArgs:     args,
				FastStartup: !flagNoFastStartup,
				Verbose:     flagVerbose,
				Env:         p.Env,
			})
			if err != nil {
				return err
			}
			proc = pr
			return nil
		}

		mu.Lock()
		if err := startProc(prep); err != nil {
			mu.Unlock()
			return err
		}
		mu.Unlock()

		fmt.Printf("[jrun] watching %s for changes (Ctrl+C to stop)...\n", prep.Info.RootDir)

		sigCh := make(chan os.Signal, 2)
		signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
		defer signal.Stop(sigCh)

		go func() {
			<-sigCh
			fmt.Println("\n[jrun] stopping...")
			cancel()
			mu.Lock()
			if proc != nil {
				proc.Stop(3 * time.Second)
				proc = nil
			}
			mu.Unlock()
		}()

		err = watcher.Watch(ctx, prep.Info.RootDir, 250*time.Millisecond, func(ev watcher.Event) {
			mu.Lock()
			defer mu.Unlock()

			if ctx.Err() != nil {
				return
			}

			if ev.BuildFileChanged {
				fmt.Println("[jrun] build/config file changed; refreshing project...")
				nextPrep, err := prepareProjectState(cmd, false, flagForceBuildTool)
				if err != nil {
					fmt.Fprintf(os.Stderr, "[jrun] refresh failed: %v\n", err)
					return
				}
				prep = nextPrep
			} else {
				stats, err := compiler.IncrementalCompile(ctx, compiler.Options{
					Project:        prep.Info,
					OutputDirs:     prep.State.OutputDirs,
					Classpath:      prep.State.Classpath,
					Env:            prep.Env,
					ForceBuildTool: flagForceBuildTool,
					Verbose:        flagVerbose,
				})
				if err != nil {
					fmt.Fprintf(os.Stderr, "[jrun] compile failed: %v\n", err)
					return
				}
				if stats.CompiledFiles == 0 && stats.CopiedResources == 0 {
					return
				}
				mode := "javac"
				if stats.UsedBuildTool {
					mode = string(prep.Info.BuildSystem)
				}
				fmt.Printf("[jrun] compiled (%s): %d java, %d resources in %s -> restarting...\n",
					mode, stats.CompiledFiles, stats.CopiedResources, stats.Duration.Round(time.Millisecond))
			}

			if proc != nil {
				proc.Stop(3 * time.Second)
				proc = nil
			}
			if err := startProc(prep); err != nil {
				fmt.Fprintf(os.Stderr, "[jrun] restart failed: %v\n", err)
			}
		})

		mu.Lock()
		if proc != nil {
			proc.Stop(3 * time.Second)
		}
		mu.Unlock()
		return err
	},
}

func init() {
	watchCmd.Flags().BoolVar(&flagRefresh, "refresh", false, "Force re-resolving classpath on startup")
	watchCmd.Flags().BoolVar(&flagForceBuildTool, "force-build-tool", false, "Always use Gradle/Maven instead of direct javac for incremental compiles")
	watchCmd.Flags().BoolVar(&flagNoFastStartup, "no-fast-startup", false, "Disable -XX:TieredStopAtLevel=1 optimization")
	watchCmd.Flags().StringVar(&flagMainClass, "main", "", "Override main class (FQCN)")
	watchCmd.Flags().StringArrayVar(&flagJVMArgs, "jvm-arg", nil, "Additional JVM argument (repeatable)")
	watchCmd.Flags().BoolVar(&flagAutoInstall, "auto-install", false, "Automatically install missing SDKMAN! versions from .sdkmanrc")
	rootCmd.AddCommand(watchCmd)
}
