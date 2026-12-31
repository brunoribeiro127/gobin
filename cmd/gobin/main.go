// Gobin manages the binaries installed with go install.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"

	"github.com/charmbracelet/x/term"
	"github.com/spf13/cobra"
	"github.com/spf13/cobra/doc"

	"github.com/brunoribeiro127/gobin/internal/gobin"
	"github.com/brunoribeiro127/gobin/internal/manager"
	"github.com/brunoribeiro127/gobin/internal/model"
	"github.com/brunoribeiro127/gobin/internal/state"
	"github.com/brunoribeiro127/gobin/internal/system"
	"github.com/brunoribeiro127/gobin/internal/toolchain"
)

// exitCodeSignalOffset is the offset for signal exit codes when terminates via
// signal.
const exitCodeSignalOffset = 128

// manDirPerm lets all users read the man pages.
const manDirPerm = 0755

func main() {
	ctx, cancel := context.WithCancel(context.Background())

	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, syscall.SIGINT, syscall.SIGTERM)

	resChan := make(chan error, 1)
	go func() {
		resChan <- run(ctx)
	}()

	select {
	case err := <-resChan:
		cancel()
		if err != nil {
			printErrors(err)
			os.Exit(1)
		}
	case sig := <-sigChan:
		cancel()

		// A second signal does not wait for the command to stop.
		select {
		case err := <-resChan:
			slog.Default().Info("command interrupted", "err", err)
		case <-sigChan:
		}

		exitWithSignal(sig)
	}
}

// printErrors prints an error, or each of them if it joins several.
func printErrors(err error) {
	joined, ok := err.(interface{ Unwrap() []error })
	if !ok {
		symbol := "✗"
		if useColors(os.Stderr) {
			symbol = "\033[31m✗\033[0m"
		}

		fmt.Fprintf(os.Stderr, "%s %s\n", symbol, err)
		return
	}

	for _, err = range joined.Unwrap() {
		printErrors(err)
	}
}

// exitWithSignal exits the program with the appropriate signal exit code.
func exitWithSignal(sig os.Signal) {
	if s, ok := sig.(syscall.Signal); ok {
		os.Exit(exitCodeSignalOffset + int(s))
	}

	os.Exit(1)
}

// run inits and runs the gobin command. It creates a new Gobin application,
// configures the command-line interface, and runs the requested command. It
// propagates the context to ensure a graceful shutdown.
func run(ctx context.Context) error {
	env := system.NewEnvironment()
	exec := system.NewExec()
	fs := system.NewFileSystem()

	goEnv, goEnvErr := system.NewGoEnv(ctx, exec)
	rt := system.NewRuntime(goEnv.Version)

	workspace, err := system.NewWorkspace(env, goEnv, fs, rt)
	if err != nil {
		return err
	}

	gobin := gobin.NewGobin(
		manager.NewGoBinaryManager(
			fs,
			rt,
			toolchain.NewGoToolchain(
				system.NewBuildInfo(),
				exec,
				toolchain.NewScanExecOutput,
			),
			workspace,
			state.NewStore(workspace.StatePath()),
		),
		fs,
		system.NewResource(exec, rt),
		os.Stdout,
		isTerminal(os.Stdout),
		useColors(os.Stdout),
		workspace,
	)

	return newRootCmd(gobin, fs, workspace, goEnvErr).ExecuteContext(ctx)
}

// useColors checks if an output is a terminal and the user wants colors in it
// (https://no-color.org).
func useColors(output *os.File) bool {
	return isTerminal(output) && os.Getenv("NO_COLOR") == ""
}

// isTerminal checks if a file is a terminal.
func isTerminal(file *os.File) bool {
	return term.IsTerminal(file.Fd())
}

// newRootCmd creates the gobin command with all its subcommands. Errors are
// returned, not printed. If the Go settings could not be read, goEnvErr makes the
// commands that need them fail.
func newRootCmd(
	gobin *gobin.Gobin,
	fs system.FileSystem,
	workspace system.Workspace,
	goEnvErr error,
) *cobra.Command {
	var verbose bool
	var parallelism int

	cmd := &cobra.Command{
		Use:               "gobin",
		Short:             "CLI to manage Go binaries",
		SilenceErrors:     true,
		SilenceUsage:      true,
		DisableAutoGenTag: true,
		PersistentPreRunE: func(_ *cobra.Command, _ []string) error {
			logger := slog.New(slog.DiscardHandler)
			if verbose {
				logger = slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{AddSource: true}))
			}

			slog.SetDefault(logger)

			if parallelism < 1 {
				return errors.New("parallelism must be greater than 0")
			}

			return nil
		},
	}

	cmd.PersistentFlags().BoolVarP(&verbose, "verbose", "v", false, "enable verbose output")
	cmd.PersistentFlags().IntVarP(
		&parallelism, "parallelism", "p", runtime.NumCPU(), "number of concurrent operations",
	)
	cmd.PersistentFlags().Lookup("parallelism").DefValue = "number of CPU cores"

	cmd.SetFlagErrorFunc(usageError)
	cmd.CompletionOptions.SetDefaultShellCompDirective(cobra.ShellCompDirectiveNoFileComp)

	// The spaces keep the descriptions aligned.
	const boolValues = "[=true|false]"
	cobra.AddTemplateFunc("hideBoolValues", func(usages string) string {
		return strings.ReplaceAll(usages, boolValues, strings.Repeat(" ", len(boolValues)))
	})
	cmd.SetUsageTemplate(strings.ReplaceAll(cmd.UsageTemplate(), ".FlagUsages", ".FlagUsages | hideBoolValues"))

	addGroup(cmd, "Manage binaries:", workspace, goEnvErr,
		newImportCmd(gobin),
		newInstallCmd(gobin),
		newMigrateCmd(gobin, fs, workspace),
		newPinCmd(gobin, fs, workspace),
		newPruneCmd(gobin, fs, workspace),
		newRebuildCmd(gobin, fs, workspace),
		newUninstallCmd(gobin, fs, workspace),
		newUpgradeCmd(gobin, fs, workspace),
	)
	addGroup(cmd, "Inspect binaries:", workspace, goEnvErr,
		newDoctorCmd(gobin),
		newExportCmd(gobin),
		newInfoCmd(gobin, fs, workspace),
		newListCmd(gobin),
		newOutdatedCmd(gobin),
		newRepoCmd(gobin, fs, workspace),
	)

	cmd.AddCommand(newManCmd(fs), newVersionCmd(gobin))

	return cmd
}

// addGroup adds commands that work with binaries, under a title in the help. They
// create the internal directories before running, or fail if the Go settings could
// not be read, because the Go binary path is unknown.
func addGroup(
	root *cobra.Command,
	title string,
	workspace system.Workspace,
	goEnvErr error,
	cmds ...*cobra.Command,
) {
	root.AddGroup(&cobra.Group{ID: title, Title: title})

	for _, cmd := range cmds {
		cmd.GroupID = title

		validateArgs := cmd.Args
		cmd.Args = func(cmd *cobra.Command, args []string) error {
			return usageError(cmd, validateArgs(cmd, args))
		}

		cmd.PreRunE = func(*cobra.Command, []string) error {
			if goEnvErr != nil {
				return fmt.Errorf("error reading Go settings: %w", goEnvErr)
			}

			return workspace.Initialize()
		}

		if goEnvErr != nil {
			cmd.ValidArgsFunction = cobra.NoFileCompletions
		}
	}

	root.AddCommand(cmds...)
}

// usageError adds how to get help to an error about the arguments or flags of a
// command. It returns nil if there is no error.
func usageError(cmd *cobra.Command, err error) error {
	if err == nil {
		return nil
	}

	return fmt.Errorf("%w\n   Run '%s --help' for usage", err, cmd.CommandPath())
}

// newDoctorCmd creates a doctor command to diagnose issues with installed
// binaries.
func newDoctorCmd(gobin *gobin.Gobin) *cobra.Command {
	var fix, asJSON bool

	cmd := &cobra.Command{
		Use:   "doctor",
		Short: "Diagnose issues for installed binaries",
		Long: `Diagnose common issues with installed Go binaries.

Checks for:
  • Broken links
  • Binaries not in PATH
  • Duplicate binaries in PATH
  • Binaries not managed by gobin
  • Pseudo-versions and orphaned binaries
  • Binaries built without Go modules
  • Go version mismatches
  • Platform mismatches (OS/architecture)
  • Retracted or deprecated modules
  • Known security vulnerabilities

Set the GOVULNDB environment variable to use another vulnerability database.

With --fix, it runs the suggested commands and shows the issues that remain. It never upgrades to a new major version.

Run this command regularly to make sure everything is ok with your installed binaries.`,
		Example: `  gobin doctor        # Show the issues, and the commands that may solve them
  gobin doctor --fix  # Run those commands`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			parallelism, _ := cmd.Flags().GetInt("parallelism")

			return gobin.DiagnoseBinaries(cmd.Context(), fix, asJSON, parallelism)
		},
	}

	cmd.Flags().BoolVar(&fix, "fix", false, "runs the commands that may solve the issues")
	cmd.Flags().BoolVar(&asJSON, "json", false, "prints the result as JSON")

	return cmd
}

// newExportCmd creates an export command to print what is needed to install the
// binaries again.
func newExportCmd(gobin *gobin.Gobin) *cobra.Command {
	var asJSON bool

	cmd := &cobra.Command{
		Use:   "export",
		Short: "Print the installed binaries, to import them later",
		Long: `Print the package and version of each binary in the Go binary path, with its name and pin kind if they are not the
default ones, and its build tags. The import command installs them again, for example on another computer.
Binaries built from local source code are only included if all their code was committed and pushed.`,
		Example: `  gobin export > binaries.txt          # Save the installed binaries to a file
  gobin export --json > binaries.json  # Save them as JSON`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return gobin.ExportBinaries(cmd.Context(), asJSON, os.Stderr)
		},
	}

	cmd.Flags().BoolVar(&asJSON, "json", false, "prints the result as JSON")

	return cmd
}

// newImportCmd creates an import command to install the binaries of an exported
// file.
func newImportCmd(gobin *gobin.Gobin) *cobra.Command {
	return &cobra.Command{
		Use:   "import [file]",
		Short: "Install the binaries of an exported file",
		Long: `Install the binaries of a file created with the export command, in the same versions. Binaries that are already
installed in that version are skipped, and the ones with another version or build tags are replaced. Other binaries are
kept.

Each line has a package, as in the install command, and can have its --name, --kind and --tags flags. The text after a #
is ignored. The file can also be the JSON of the export command.`,
		Example: `  gobin import binaries.txt  # Install the binaries of a file`,
		Args:    cobra.ExactArgs(1),
		ValidArgsFunction: func(_ *cobra.Command, args []string, _ string) ([]string, cobra.ShellCompDirective) {
			if len(args) > 0 {
				return nil, cobra.ShellCompDirectiveNoFileComp
			}

			return nil, cobra.ShellCompDirectiveDefault
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			parallelism, _ := cmd.Flags().GetInt("parallelism")

			file, err := os.Open(args[0])
			if err != nil {
				return err
			}
			defer file.Close()

			return gobin.ImportBinaries(cmd.Context(), parallelism, file)
		},
	}
}

// newInfoCmd creates a info command to print information about a binary.
func newInfoCmd(
	gobin *gobin.Gobin,
	fs system.FileSystem,
	workspace system.Workspace,
) *cobra.Command {
	var asJSON bool

	cmd := &cobra.Command{
		Use:               "info [binary]",
		Short:             "Print information about a binary",
		Args:              cobra.ExactArgs(1),
		ValidArgsFunction: completeBinaries(fs, workspace.GoBinPath()),
		RunE: func(_ *cobra.Command, args []string) error {
			bins, err := parseBinaries(args)
			if err != nil {
				return err
			}

			return gobin.PrintBinaryInfo(bins[0], asJSON)
		},
	}

	cmd.Flags().BoolVar(&asJSON, "json", false, "prints the result as JSON")

	return cmd
}

// newInstallCmd creates a install command to install packages.
func newInstallCmd(gobin *gobin.Gobin) *cobra.Command {
	kind := model.KindLatest
	var name string
	var tags model.Tags

	cmd := &cobra.Command{
		Use:   "install [packages]",
		Short: "Install packages",
		Long: `Install compiles and installs the packages named by the import paths. You can specify the pin kind to create
[latest (default), major, minor].

The package version is optional, defaults to "latest". It can also be a branch or a commit, to install changes that are
not released yet. The upgrade command only replaces them with a newer release.
The GOFLAGS environment variable can be used to define other build flags.`,
		Example: `  gobin install github.com/go-delve/delve/cmd/dlv                        # Install latest version (dlv)
  gobin install github.com/go-delve/delve/cmd/dlv@latest                 # Install latest version (dlv)
  gobin install github.com/go-delve/delve/cmd/dlv@v1                     # Install latest v1 minor version (dlv)
  gobin install github.com/go-delve/delve/cmd/dlv@v1.25                  # Install latest v1.25 patch version (dlv)
  gobin install github.com/go-delve/delve/cmd/dlv@v1.25.1                # Install specific version (dlv)
  gobin install github.com/go-delve/delve/cmd/dlv@master                 # Install last commit of a branch (dlv)
  gobin install github.com/go-delve/delve/cmd/dlv@v1.25.1 --kind latest  # Install and pin latest version (dlv)
  gobin install github.com/go-delve/delve/cmd/dlv@v1.25.1 --kind major   # Install and pin major version (dlv-v1)
  gobin install github.com/go-delve/delve/cmd/dlv@v1.25.1 --kind minor   # Install and pin minor version (dlv-v1.25)
  gobin install github.com/go-delve/delve/cmd/dlv --name debugger        # Install with another name (debugger)
  gobin install github.com/golang-migrate/migrate/v4/cmd/migrate --tags postgres,mysql  # Install with build tags`,
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			parallelism, _ := cmd.Flags().GetInt("parallelism")

			if cmd.Flags().Changed("name") {
				if err := validateName(name, args); err != nil {
					return err
				}
			}

			packages := make([]model.Package, len(args))
			for i, arg := range args {
				pkg := model.NewPackage(arg)
				if !pkg.IsValid() {
					return fmt.Errorf("invalid package argument: %s", arg)
				}

				packages[i] = pkg
			}

			return gobin.InstallPackages(cmd.Context(), parallelism, name, kind, tags, packages...)
		},
	}

	cmd.Flags().VarP(
		&kind,
		"kind",
		"k",
		"pin kind [latest, major, minor]",
	)

	cmd.Flags().StringVar(
		&name,
		"name",
		"",
		"binary name, instead of the default one (only for a single package)",
	)

	cmd.Flags().Var(&tags, "tags", "build tags, separated by commas, instead of the ones in GOFLAGS")

	return cmd
}

// validateName checks the binary name to install the given packages with.
func validateName(name string, packages []string) error {
	if len(packages) > 1 {
		return errors.New("--name can only be used with a single package")
	}

	return model.ValidateBinaryName(name)
}

// newListCmd creates a list command to list installed binaries.
func newListCmd(gobin *gobin.Gobin) *cobra.Command {
	var managed, asJSON bool

	cmd := &cobra.Command{
		Use:   "list",
		Short: "List binaries",
		Long: `List binaries in the Go binary path, and mark the ones that are not managed by gobin. With --managed, list all
managed binaries, and mark the ones that are pinned.`,
		Example: `  gobin list            # List binaries in the Go binary path
  gobin list --managed  # List all managed binaries`,
		Args: cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			return gobin.ListBinaries(managed, asJSON)
		},
	}

	cmd.Flags().BoolVarP(
		&managed,
		"managed",
		"m",
		false,
		"list all managed binaries",
	)

	cmd.Flags().BoolVar(&asJSON, "json", false, "prints the result as JSON")

	return cmd
}

// newManCmd creates a man command to generate the man pages from the help.
func newManCmd(fs system.FileSystem) *cobra.Command {
	return &cobra.Command{
		Use:   "man [directory]",
		Short: "Generate the man pages",
		Long: `Generate the man pages of gobin and its commands in a directory, which is created if needed.
To read them with "man gobin", use a directory where man looks for pages.`,
		Example: `  gobin man ~/go/share/man/man1  # Works if ~/go/bin is in PATH`,
		Args: func(cmd *cobra.Command, args []string) error {
			return usageError(cmd, cobra.ExactArgs(1)(cmd, args))
		},
		ValidArgsFunction: func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
			return nil, cobra.ShellCompDirectiveFilterDirs
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := fs.CreateDir(args[0], manDirPerm); err != nil {
				return err
			}

			return doc.GenManTree(cmd.Root(), &doc.GenManHeader{Source: "gobin", Manual: "gobin manual"}, args[0])
		},
	}
}

// newMigrateCmd creates a migrate command to migrate binaries to be managed
// internally.
func newMigrateCmd(
	gobin *gobin.Gobin,
	fs system.FileSystem,
	workspace system.Workspace,
) *cobra.Command {
	var migrateAll, dryRun bool

	cmd := &cobra.Command{
		Use:   "migrate [binaries]",
		Short: "Migrate specific binaries or all with --all",
		Long:  `Migrate binaries to be managed internally. You can migrate specific binaries or all binaries.`,
		Example: `  gobin migrate dlv                        # Migrate specific binary
  gobin migrate dlv golangci-lint mockery  # Migrate multiple binaries
  gobin migrate --all                      # Migrate all binaries
  gobin migrate --all --dry-run            # Show what would be migrated`,
		Args:              cobra.ArbitraryArgs,
		ValidArgsFunction: completeBinaries(fs, workspace.GoBinPath()),
		RunE: func(cmd *cobra.Command, args []string) error {
			bins, err := parseBinaries(args)
			if err != nil {
				return err
			}

			if err = checkAllFlag(migrateAll, args, "migrate"); err != nil {
				return err
			}

			return gobin.MigrateBinaries(cmd.Context(), dryRun, bins...)
		},
	}

	cmd.Flags().BoolVarP(
		&migrateAll,
		"all",
		"a",
		false,
		"migrates all binaries",
	)

	cmd.Flags().BoolVarP(&dryRun, "dry-run", "n", false, "shows what would be done, without doing it")

	return cmd
}

// newOutdatedCmd creates a outdated command to list outdated binaries.
func newOutdatedCmd(gobin *gobin.Gobin) *cobra.Command {
	var checkMajor, asJSON bool

	cmd := &cobra.Command{
		Use:   "outdated",
		Short: "List outdated binaries",
		Long: `List binaries that have newer versions available. By default, only minor and patch
updates are shown. Use --major to include potentially breaking major version upgrades. If a binary
is pinned, it will check the latest version available for the pinned version. `,
		Example: `  gobin outdated          # Show outdated binaries (minor/patch only)
  gobin outdated --major  # Include major version upgrades`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			parallelism, _ := cmd.Flags().GetInt("parallelism")

			return gobin.ListOutdatedBinaries(cmd.Context(), checkMajor, asJSON, parallelism)
		},
	}

	cmd.Flags().BoolVarP(
		&checkMajor,
		"major",
		"m",
		false,
		"checks for major versions",
	)

	cmd.Flags().BoolVar(&asJSON, "json", false, "prints the result as JSON")

	return cmd
}

// newPinCmd creates a pin command to pin managed binaries.
func newPinCmd(
	gobin *gobin.Gobin,
	fs system.FileSystem,
	workspace system.Workspace,
) *cobra.Command {
	kind := model.KindLatest

	cmd := &cobra.Command{
		Use:   "pin [binaries]",
		Short: "Pin binaries to the Go binary path",
		Long:  `Pin managed binaries to the Go binary path.`,
		Example: `  gobin pin dlv                     # Pin latest version (dlv)
  gobin pin dlv@v1                  # Pin latest v1 minor version (dlv)
  gobin pin dlv@v1.25               # Pin latest v1.25 patch version (dlv)
  gobin pin dlv@v1.25.1             # Pin specific version (dlv)
  gobin pin dlv mockery@v3.5        # Pin multiple binaries to latest version (dlv, mockery)
  gobin pin dlv@v1 --kind major     # Pin latest v1 minor version (dlv-v1)
  gobin pin dlv@v1.25 --kind minor  # Pin latest v1.25 patch version (dlv-v1.25)`,
		Args:              cobra.MinimumNArgs(1),
		ValidArgsFunction: completeBinaries(fs, workspace.InternalBinPath()),
		RunE: func(cmd *cobra.Command, args []string) error {
			bins, err := parseBinaries(args)
			if err != nil {
				return err
			}

			return gobin.PinBinaries(cmd.Context(), kind, bins...)
		},
	}

	cmd.Flags().VarP(
		&kind,
		"kind",
		"k",
		"pin kind [latest, major, minor]",
	)

	return cmd
}

// newPruneCmd creates a prune command to prune binaries.
func newPruneCmd(
	gobin *gobin.Gobin,
	fs system.FileSystem,
	workspace system.Workspace,
) *cobra.Command {
	var pruneAll, yes, dryRun bool

	cmd := &cobra.Command{
		Use:   "prune [binaries]",
		Short: "Prune specific binaries or all with --all",
		Long: `Prune binaries from the internal binary directory. You can prune specific binaries or all binaries.
Pinned binaries are kept. With --all, it shows what will be deleted and asks for confirmation.`,
		Example: `  gobin prune dlv                        # Prune specific binary
  gobin prune dlv@v1                     # Prune specific binary with major version
  gobin prune dlv@v1.25                  # Prune specific binary with minor version
  gobin prune dlv@v1.25.1                # Prune specific binary with patch version
  gobin prune dlv golangci-lint mockery  # Prune multiple binaries
  gobin prune --all                      # Prune all binaries
  gobin prune --all --yes                # Prune all binaries without asking
  gobin prune --all --dry-run            # Show what would be deleted`,
		Args:              cobra.ArbitraryArgs,
		ValidArgsFunction: completeBinaries(fs, workspace.InternalBinPath()),
		RunE: func(cmd *cobra.Command, args []string) error {
			bins, err := parseBinaries(args)
			if err != nil {
				return err
			}

			if err = checkAllFlag(pruneAll, args, "prune"); err != nil {
				return err
			}

			var stdIn io.Reader
			if pruneAll && !yes && !dryRun {
				if !isTerminal(os.Stdin) {
					return errors.New("cannot ask for confirmation without a terminal (use --yes to not be asked)")
				}
				stdIn = os.Stdin
			}

			return gobin.PruneBinaries(cmd.Context(), stdIn, dryRun, bins...)
		},
	}

	cmd.Flags().BoolVarP(
		&pruneAll,
		"all",
		"a",
		false,
		"prunes all binaries",
	)

	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "does not ask for confirmation")

	cmd.Flags().BoolVarP(&dryRun, "dry-run", "n", false, "shows what would be done, without doing it")

	return cmd
}

// newRebuildCmd creates a rebuild command to build installed binaries again.
func newRebuildCmd(
	gobin *gobin.Gobin,
	fs system.FileSystem,
	workspace system.Workspace,
) *cobra.Command {
	var rebuildAll bool

	cmd := &cobra.Command{
		Use:   "rebuild [binaries]",
		Short: "Rebuild specific binaries or all with --all",
		Long: `Rebuild binaries and their dependencies with the current Go version. It always builds the installed version again,
even if there is a newer one. Binaries built from local source code are skipped, unless all their code was committed and
pushed. Build tags are kept, but not other build flags: set them again with the GOFLAGS environment variable.`,
		Example: `  gobin rebuild dlv                        # Rebuild specific binary
  gobin rebuild dlv-v1                     # Rebuild specific pinned binary
  gobin rebuild dlv golangci-lint mockery  # Rebuild multiple binaries
  gobin rebuild --all                      # Rebuild all binaries`,
		Args:              cobra.ArbitraryArgs,
		ValidArgsFunction: completeBinaries(fs, workspace.GoBinPath()),
		RunE: func(cmd *cobra.Command, args []string) error {
			parallelism, _ := cmd.Flags().GetInt("parallelism")

			bins, err := parseBinaries(args)
			if err != nil {
				return err
			}

			if err = checkAllFlag(rebuildAll, args, "rebuild"); err != nil {
				return err
			}

			return gobin.RebuildBinaries(cmd.Context(), parallelism, bins...)
		},
	}

	cmd.Flags().BoolVarP(&rebuildAll, "all", "a", false, "rebuilds all binaries")

	return cmd
}

// newRepoCmd creates a repo command to show/open the repository URL for a
// binary.
func newRepoCmd(
	gobin *gobin.Gobin,
	fs system.FileSystem,
	workspace system.Workspace,
) *cobra.Command {
	var open bool

	cmd := &cobra.Command{
		Use:   "repo [binary]",
		Short: "Show binary repository",
		Long: `Show the repository URL for a Go binary.

The repository URL is determined from the module's origin information,
falling back to constructing the URL from the module path if not available.`,
		Example: `  gobin repo dlv         # Print repository URL
  gobin repo dlv --open  # Open repository in browser`,
		Args:              cobra.ExactArgs(1),
		ValidArgsFunction: completeBinaries(fs, workspace.GoBinPath()),
		RunE: func(cmd *cobra.Command, args []string) error {
			bins, err := parseBinaries(args)
			if err != nil {
				return err
			}

			return gobin.ShowBinaryRepository(cmd.Context(), bins[0], open)
		},
	}

	cmd.Flags().BoolVarP(
		&open,
		"open",
		"o",
		false,
		"opens the repository in the default browser",
	)

	return cmd
}

// newUninstallCmd creates a uninstall command to uninstall a binary.
func newUninstallCmd(
	gobin *gobin.Gobin,
	fs system.FileSystem,
	workspace system.Workspace,
) *cobra.Command {
	return &cobra.Command{
		Use:               "uninstall [binaries]",
		Short:             "Uninstall binaries",
		Long:              `Uninstall binaries from the Go binary path. The files of managed binaries are kept, until they are pruned.`,
		Args:              cobra.MinimumNArgs(1),
		ValidArgsFunction: completeBinaries(fs, workspace.GoBinPath()),
		RunE: func(cmd *cobra.Command, args []string) error {
			bins, err := parseBinaries(args)
			if err != nil {
				return err
			}

			return gobin.UninstallBinaries(cmd.Context(), bins...)
		},
	}
}

// newUpgradeCmd creates a upgrade command to upgrade a binary.
func newUpgradeCmd(
	gobin *gobin.Gobin,
	fs system.FileSystem,
	workspace system.Workspace,
) *cobra.Command {
	var upgradeAll bool
	var majorUpgrade, dryRun bool

	cmd := &cobra.Command{
		Use:   "upgrade [binaries]",
		Short: "Upgrade specific binaries or all with --all",
		Long: `Upgrade binaries to their latest versions. You can upgrade specific binaries or all outdated ones.
If a binary is pinned, it will be upgraded to the latest pinned version available. Build tags are kept.
If --major flag is specified, the binary will be upgraded to the latest major version available.`,
		Example: `  gobin upgrade dlv                        # Upgrade specific binary
  gobin upgrade dlv golangci-lint mockery  # Upgrade multiple binaries
  gobin upgrade --all                      # Upgrade all outdated binaries
  gobin upgrade --all --major              # Include major version upgrades
  gobin upgrade --all --dry-run            # Show what would be upgraded`,
		Args:              cobra.ArbitraryArgs,
		ValidArgsFunction: completeBinaries(fs, workspace.GoBinPath()),
		RunE: func(cmd *cobra.Command, args []string) error {
			parallelism, _ := cmd.Flags().GetInt("parallelism")

			bins, err := parseBinaries(args)
			if err != nil {
				return err
			}

			if err = checkAllFlag(upgradeAll, args, "upgrade"); err != nil {
				return err
			}

			return gobin.UpgradeBinaries(cmd.Context(), majorUpgrade, dryRun, parallelism, bins...)
		},
	}

	cmd.Flags().BoolVarP(
		&upgradeAll,
		"all",
		"a",
		false,
		"upgrades all binaries",
	)

	cmd.Flags().BoolVarP(
		&majorUpgrade,
		"major",
		"m",
		false,
		"upgrades major version",
	)

	cmd.Flags().BoolVarP(&dryRun, "dry-run", "n", false, "shows what would be done, without doing it")

	return cmd
}

// newVersionCmd creates a version command to print the version of the package.
func newVersionCmd(gobin *gobin.Gobin) *cobra.Command {
	var short bool

	var cmd = &cobra.Command{
		Use:   "version",
		Short: "Shows the package version",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			path, err := os.Executable()
			if err != nil {
				return err
			}

			if short {
				return gobin.PrintShortVersion(path)
			}

			return gobin.PrintVersion(path)
		},
	}

	cmd.Flags().BoolVarP(
		&short,
		"short",
		"s",
		false,
		"prints short version info",
	)

	return cmd
}

// parseBinaries parses binary arguments. On Windows, the extension is optional.
func parseBinaries(args []string) ([]model.Binary, error) {
	bins := make([]model.Binary, len(args))
	for i, arg := range args {
		bins[i] = model.NewBinaryFromString(arg)
		if !bins[i].IsValid() {
			return nil, fmt.Errorf("invalid binary argument: %s", arg)
		}
		if runtime.GOOS == system.OSWindows {
			bins[i].Extension = ".exe"
		}
	}

	return bins, nil
}

// checkAllFlag checks that a command gets either binaries or the --all flag. The
// action is the name of the command, to use in the error.
func checkAllFlag(all bool, args []string, action string) error {
	if all && len(args) > 0 {
		return errors.New("cannot use --all with specific binaries")
	} else if !all && len(args) == 0 {
		return fmt.Errorf("no binaries specified (use --all to %s all)", action)
	}

	return nil
}

// completeBinaries returns a function that completes arguments with the names of
// the binaries in a directory.
func completeBinaries(fs system.FileSystem, path string) cobra.CompletionFunc {
	return func(_ *cobra.Command, _ []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		bins, err := fs.ListBinaries(path)
		if err != nil {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}

		var matches []string
		for _, bin := range bins {
			if name := filepath.Base(bin); strings.HasPrefix(name, toComplete) {
				matches = append(matches, name)
			}
		}

		return matches, cobra.ShellCompDirectiveNoFileComp
	}
}
