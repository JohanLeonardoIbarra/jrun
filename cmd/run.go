package cmd

import (
	"fmt"
	"os"
	"time"

	"github.com/johan/gradle-tools/internal/cache"
	"github.com/johan/gradle-tools/internal/compiler"
	"github.com/johan/gradle-tools/internal/project"
	"github.com/johan/gradle-tools/internal/resolver"
	"github.com/johan/gradle-tools/internal/runner"
	"github.com/johan/gradle-tools/internal/sdkman"
	"github.com/spf13/cobra"
)

var (
	flagRefresh       bool
	flagCompile       bool
	flagNoFastStartup bool
	flagMainClass     string
	flagJVMArgs       []string
	flagDryRun        bool
	flagAutoInstall   bool
)

type preparedProject struct {
	Mgr   *sdkman.Manager
	Info  *project.Info
	Env   []string
	State *cache.State
}

func prepareProjectState(cmd *cobra.Command, forceRefresh, forceBuildTool bool) (*preparedProject, error) {
	start := time.Now()
	ctx := cmd.Context()

	mgr, err := sdkman.NewManager()
	if err != nil {
		return nil, err
	}

	info, err := project.Detect(flagDir, mgr)
	if err != nil {
		return nil, err
	}
	if info.BuildSystem == project.BuildUnknown {
		return nil, fmt.Errorf("no Gradle or Maven project found in %s", info.RootDir)
	}

	if err := ensureRequiredTools(cmd, mgr, info); err != nil {
		return nil, err
	}

	env := sdkman.BuildEnv(os.Environ(), info.SelectedCandidates())
	buildHash, err := cache.ComputeBuildHash(info)
	if err != nil {
		return nil, err
	}

	st, err := cache.Load(info.RootDir)
	if err != nil && flagVerbose {
		fmt.Fprintf(os.Stderr, "[jrun] cache load warning: %v\n", err)
	}

	cacheHit := st != nil && st.BuildHash == buildHash && !forceRefresh && len(st.Classpath) > 0
	if cacheHit {
		if flagVerbose {
			fmt.Printf("[jrun] cache hit (%s)\n", buildHash[:12])
		}
		stats, err := compiler.IncrementalCompile(ctx, compiler.Options{
			Project:        info,
			OutputDirs:     st.OutputDirs,
			Classpath:      st.Classpath,
			Env:            env,
			ForceBuildTool: forceBuildTool,
			Verbose:        flagVerbose,
		})
		if err != nil {
			return nil, err
		}
		if stats.CompiledFiles > 0 || stats.CopiedResources > 0 {
			mode := "javac"
			if stats.UsedBuildTool {
				mode = string(info.BuildSystem)
			}
			fmt.Printf("[jrun] incremental compile (%s): %d java, %d resources in %s\n",
				mode, stats.CompiledFiles, stats.CopiedResources, stats.Duration.Round(time.Millisecond))
		}
	} else {
		fmt.Printf("[jrun] resolving classpath via %s...\n", info.BuildSystem)
		res, err := resolver.Resolve(ctx, info, env, flagVerbose)
		if err != nil {
			return nil, err
		}
		javaVer := ""
		if req, ok := info.Tools["java"]; ok && req.Resolved {
			javaVer = req.Candidate.Version
		}
		st = &cache.State{
			BuildHash:   buildHash,
			BuildSystem: info.BuildSystem,
			MainClass:   res.MainClass,
			OutputDirs:  res.OutputDirs,
			Classpath:   res.Classpath,
			JavaVersion: javaVer,
		}
		if err := cache.Save(info.RootDir, st); err != nil {
			return nil, err
		}
		fmt.Printf("[jrun] resolved %d classpath entries in %s\n", len(st.Classpath), time.Since(start).Round(time.Millisecond))
	}

	return &preparedProject{
		Mgr:   mgr,
		Info:  info,
		Env:   env,
		State: st,
	}, nil
}

var runCmd = &cobra.Command{
	Use:   "run [-- app-args...]",
	Short: "Run the Java/Spring project directly on the JVM using cached classpath",
	RunE: func(cmd *cobra.Command, args []string) error {
		prep, err := prepareProjectState(cmd, flagRefresh, flagCompile)
		if err != nil {
			return err
		}

		mainClass := prep.State.MainClass
		if flagMainClass != "" {
			mainClass = flagMainClass
		}

		return runner.Run(cmd.Context(), runner.Options{
			ProjectDir:  prep.Info.RootDir,
			MainClass:   mainClass,
			Classpath:   prep.State.Classpath,
			JVMArgs:     flagJVMArgs,
			AppArgs:     args,
			FastStartup: !flagNoFastStartup,
			DryRun:      flagDryRun,
			Verbose:     flagVerbose,
			Env:         prep.Env,
		})
	},
}

func ensureRequiredTools(cmd *cobra.Command, mgr *sdkman.Manager, info *project.Info) error {
	installedAny := false
	for _, tool := range sdkman.SupportedTools {
		req := info.Tools[tool]
		if !req.Missing {
			continue
		}
		if !flagAutoInstall {
			return fmt.Errorf(
				"%s %s required by .sdkmanrc is not installed in SDKMAN! (run with --auto-install or 'jrun sdk install %s %s')",
				tool, req.RequestedVersion, tool, req.RequestedVersion,
			)
		}
		fmt.Printf("[jrun] installing %s %s via SDKMAN!...\n", tool, req.RequestedVersion)
		if err := mgr.Install(cmd.Context(), tool, req.RequestedVersion); err != nil {
			return err
		}
		installedAny = true
	}
	if installedAny {
		updated, err := project.Detect(info.RootDir, mgr)
		if err != nil {
			return err
		}
		*info = *updated
	}
	return nil
}

func init() {
	runCmd.Flags().BoolVar(&flagRefresh, "refresh", false, "Force re-resolving classpath and main class")
	runCmd.Flags().BoolVar(&flagCompile, "compile", false, "Run build tool compile task before launching on cache hit")
	runCmd.Flags().BoolVar(&flagNoFastStartup, "no-fast-startup", false, "Disable -XX:TieredStopAtLevel=1 optimization")
	runCmd.Flags().StringVar(&flagMainClass, "main", "", "Override main class (FQCN)")
	runCmd.Flags().StringArrayVar(&flagJVMArgs, "jvm-arg", nil, "Additional JVM argument (repeatable)")
	runCmd.Flags().BoolVar(&flagDryRun, "dry-run", false, "Print the java command without executing it")
	runCmd.Flags().BoolVar(&flagAutoInstall, "auto-install", false, "Automatically install missing SDKMAN! versions from .sdkmanrc")
	rootCmd.AddCommand(runCmd)
}
