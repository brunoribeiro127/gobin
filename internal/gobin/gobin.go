// Package gobin runs the commands of the CLI and prints their results.
package gobin

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"go/version"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"unicode/utf16"

	"github.com/charmbracelet/x/ansi"
	"golang.org/x/sync/errgroup"

	"github.com/brunoribeiro127/gobin/internal/manager"
	"github.com/brunoribeiro127/gobin/internal/model"
	"github.com/brunoribeiro127/gobin/internal/system"
	"github.com/brunoribeiro127/gobin/internal/toolchain"
)

const (
	// linkConflictRemedy tells how to install several versions of a binary.
	linkConflictRemedy = "To install several versions, give each its own link: --kind major or --kind minor"

	// columnGap separates the columns of a table.
	columnGap = "  "

	// maxColumnWidth is the width of the longest cell that others align with.
	maxColumnWidth = 60

	// maxVulnerabilities is how many vulnerabilities doctor shows for a binary,
	// unless the output is verbose.
	maxVulnerabilities = 3

	// notInPathIssue is the type of the issue for a binary that is not in PATH.
	notInPathIssue = "not-in-path"

	// The commands that may solve the issues found by doctor.
	migrateAction   = "migrate"
	rebuildAction   = "rebuild"
	uninstallAction = "uninstall"
	upgradeAction   = "upgrade"
)

// Gobin is an application that manages Go binaries.
type Gobin struct {
	binaryManager manager.BinaryManager
	fs            system.FileSystem
	resource      system.Resource
	stdOut        io.Writer
	isTerminal    bool
	useColors     bool
	workspace     system.Workspace
}

// NewGobin creates a new Gobin application. Errors are returned, not
// printed. The progress is only shown if isTerminal is true. If useColors is
// false, the output has no color codes.
func NewGobin(
	binaryManager manager.BinaryManager,
	fs system.FileSystem,
	resource system.Resource,
	stdOut io.Writer,
	isTerminal bool,
	useColors bool,
	workspace system.Workspace,
) *Gobin {
	return &Gobin{
		binaryManager: binaryManager,
		fs:            fs,
		resource:      resource,
		stdOut:        stdOut,
		isTerminal:    isTerminal,
		useColors:     useColors,
		workspace:     workspace,
	}
}

// DiagnoseBinaries prints a report with the issues of all binaries in the Go
// binary directory, and the commands that may solve them. It returns an error if
// the binaries cannot be listed, or if any check fails. The command runs in
// parallel, launching go routines to diagnose binaries up to the given
// parallelism. If fix is true, it runs those commands first, and the report has
// the issues that remain. If asJSON is true, it prints all binaries as JSON instead.
func (g *Gobin) DiagnoseBinaries(ctx context.Context, fix, asJSON bool, parallelism int) error {
	reports, diagErr := g.diagnosticReports(ctx, parallelism)
	if fix && ctx.Err() == nil {
		diagErr = errors.Join(diagErr, g.fixBinaries(ctx, asJSON, parallelism, reports))
	}

	if reports == nil || ctx.Err() != nil {
		return diagErr
	}

	var err error
	if asJSON {
		err = g.printJSON(reports)
	} else {
		err = g.printDiagnostics(ctx, reports)
	}
	if err != nil {
		return err
	}

	// The report has the reason of each failed check.
	if slices.ContainsFunc(reports, func(r model.DiagnosticReport) bool { return len(r.FailedChecks) > 0 }) {
		return errors.Join(diagErr, errors.New("some checks could not be done"))
	}

	return diagErr
}

// ExportBinaries prints what [Gobin.ImportBinaries] needs to install each binary in the
// Go binary directory again, as a line or as JSON if asJSON is true. It writes a
// warning for each binary that is not included, because its source code cannot be
// downloaded.
func (g *Gobin) ExportBinaries(ctx context.Context, asJSON bool, warnings io.Writer) error {
	infos, err := g.binaryManager.AllBinaryInfos(false)
	if err != nil {
		return err
	}

	slices.SortFunc(infos, func(a, b model.BinaryInfo) int { return strings.Compare(a.Binary.Name, b.Binary.Name) })

	binaries := make([]model.ExportedBinary, 0, len(infos))
	var lines strings.Builder
	for _, info := range infos {
		if checkErr := g.binaryManager.CheckDownloadable(ctx, info); checkErr != nil {
			fmt.Fprintf(warnings, "- %s  %s, skipped\n", info.Binary.Name, checkErr)
			continue
		}

		bin := model.NewExportedBinary(info)
		binaries = append(binaries, bin)
		lines.WriteString(bin.String() + "\n")
	}

	if asJSON {
		return g.printJSON(binaries)
	}

	_, err = io.WriteString(g.stdOut, lines.String())
	return err
}

// ImportBinaries installs the binaries of an exported file, except the ones that
// are already installed with the same version and build tags. It installs nothing if
// the file is not valid. It returns an error if any of the binaries cannot be
// installed. The command runs in parallel, launching go routines to install binaries
// up to the given parallelism.
func (g *Gobin) ImportBinaries(ctx context.Context, parallelism int, file io.Reader) error {
	binaries, err := parseExportedFile(file)
	if err != nil {
		return err
	}

	infos, err := g.binaryManager.AllBinaryInfos(false)
	if err != nil {
		return err
	}

	installed := map[string]model.ExportedBinary{}
	for _, info := range infos {
		installed[info.Binary.Name] = model.NewExportedBinary(info)
	}

	getName := func(bin model.ExportedBinary) string {
		name, _ := bin.LinkName()
		return name
	}

	return runWithProgress(ctx, g, parallelism, binaries, getName, "installed", "already installed",
		func(bin model.ExportedBinary, onProgress func(string)) (result, error) {
			if old := installed[getName(bin)]; old.Package == bin.Package && slices.Equal(old.Tags, bin.Tags) {
				return result{unchanged: true}, nil
			}

			newBin, installErr := g.binaryManager.InstallPackage(
				ctx,
				bin.Package,
				bin.Name,
				bin.Kind,
				bin.Tags,
				onProgress,
			)
			return result{text: newBin.Version.String()}, installError(bin.Package, installErr)
		},
	)
}

// InstallPackages installs the given packages. If name is not empty, the binary
// gets that name instead of the default one, which only works for a single
// package. All of them are built with the given tags, if any. It returns an error if
// any of the packages cannot be installed, or if two of them need the same link. The
// command runs in parallel, launching go routines to install the packages up to the
// given parallelism.
func (g *Gobin) InstallPackages(
	ctx context.Context,
	parallelism int,
	name string,
	kind model.Kind,
	tags model.Tags,
	packages ...model.Package,
) error {
	packages = slices.Clone(packages)
	slices.SortFunc(packages, func(a, b model.Package) int { return strings.Compare(a.String(), b.String()) })
	packages = slices.Compact(packages)

	if err := checkLinkConflicts(packages, kind); err != nil {
		return err
	}

	getName := func(pkg model.Package) string {
		if name != "" {
			return name
		}

		return pkg.BinaryName()
	}

	return runWithProgress(ctx, g, parallelism, packages, getName, "installed", "",
		func(pkg model.Package, onProgress func(string)) (result, error) {
			bin, err := g.binaryManager.InstallPackage(ctx, pkg, name, kind, tags, onProgress)
			return result{text: bin.Version.String()}, installError(pkg, err)
		},
	)
}

// ListBinaries prints a table with the binaries in the Go binary directory, or
// with the managed binaries if managed is true. It marks the ones that are not
// managed, or the managed ones that are pinned. It returns an error if the
// binaries cannot be listed. If asJSON is true, it prints them as JSON instead.
func (g *Gobin) ListBinaries(managed, asJSON bool) error {
	binInfos, err := g.binaryManager.AllBinaryInfos(managed)
	if err != nil {
		return err
	}

	slices.SortFunc(binInfos, func(a, b model.BinaryInfo) int {
		return cmp.Or(
			strings.Compare(a.Binary.Name, b.Binary.Name),
			b.Module.Version.Compare(a.Module.Version),
		)
	})

	if asJSON {
		return g.printJSON(binInfos)
	}

	if len(binInfos) == 0 {
		message := "No binaries installed"
		if managed {
			message = "No managed binaries"
		}

		_, err = fmt.Fprintln(g.stdOut, message)
		return err
	}

	rows := [][]string{{"NAME", "VERSION", "MODULE", ""}}
	for _, info := range binInfos {
		var mark string
		if managed && info.IsPinned {
			mark = g.colorize("pinned", "green")
		} else if !managed && !info.IsManaged {
			mark = g.colorize("not managed", "grey")
		}

		rows = append(rows, []string{info.Binary.Name, info.Module.Version.String(), info.Module.Path, mark})
	}

	return g.printRows(rows)
}

// ListOutdatedBinaries prints a table with the outdated binaries in the Go binary
// directory, and how to upgrade them. It returns an error if the binaries cannot
// be listed or checked. The command runs in parallel, launching go routines to
// check the binaries up to the given parallelism. If asJSON is true, it prints the
// binaries as JSON instead.
func (g *Gobin) ListOutdatedBinaries(
	ctx context.Context,
	checkMajor bool,
	asJSON bool,
	parallelism int,
) error {
	binInfos, err := g.binaryManager.AllBinaryInfos(false)
	if err != nil {
		return err
	}

	var (
		mutex    sync.Mutex
		outdated = make([]model.BinaryUpgradeInfo, 0, len(binInfos))
		getName  = func(info model.BinaryInfo) string { return filepath.Base(info.FullPath) }
	)

	checkErr := runWithProgress(ctx, g, parallelism, binInfos, getName, "", "",
		func(info model.BinaryInfo, onProgress func(string)) (result, error) {
			onProgress("checking for updates")

			upgradeInfo, infoErr := g.binaryManager.BinaryUpgradeInfo(ctx, info, checkMajor)
			if errors.Is(infoErr, toolchain.ErrBinaryBuiltWithoutGoModules) {
				return result{}, nil
			} else if infoErr != nil {
				return result{}, binaryError("checking", getName(info), infoErr)
			}

			if upgradeInfo.IsUpgradeAvailable {
				mutex.Lock()
				defer mutex.Unlock()
				outdated = append(outdated, upgradeInfo)
			}

			return result{}, nil
		},
	)

	if ctx.Err() != nil {
		return checkErr
	}

	slices.SortFunc(outdated, func(a, b model.BinaryUpgradeInfo) int {
		return strings.Compare(a.Binary.Name, b.Binary.Name)
	})

	if asJSON {
		return errors.Join(checkErr, g.printJSON(outdated))
	}

	if len(outdated) == 0 {
		if checkErr == nil {
			_, err = fmt.Fprintln(g.stdOut, g.colorize("✓", "green")+" All binaries are up to date")
		}

		return errors.Join(checkErr, err)
	}

	rows := [][]string{{"NAME", "CURRENT", "LATEST", "MODULE"}}
	for _, info := range outdated {
		rows = append(rows, []string{
			info.Binary.Name,
			g.colorize(info.Module.Version.String(), "red"),
			g.colorize(info.LatestModule.Version.String(), "green"),
			info.Module.Path,
		})
	}

	upgradeCommand := "gobin upgrade --all"
	if checkMajor {
		upgradeCommand += " --major"
	}

	rows = append(rows, []string{""}, []string{fmt.Sprintf(
		"%d of %d binaries outdated. To upgrade them: %s", len(outdated), len(binInfos), upgradeCommand,
	)})

	return errors.Join(checkErr, g.printRows(rows))
}

// MigrateBinaries migrates the given binaries, or all binaries in the Go binary
// directory, to be managed internally. It returns an error if any of the binaries
// cannot be migrated, or if a given binary is already managed. If dryRun is true,
// it only shows what it would migrate.
func (g *Gobin) MigrateBinaries(ctx context.Context, dryRun bool, bins ...model.Binary) error {
	binPaths, err := g.binaryPaths(bins)
	if err != nil {
		return err
	}

	doneWord := "migrated"
	if dryRun {
		doneWord = "to migrate"
	}

	return runWithProgress(ctx, g, 1, binPaths, filepath.Base, doneWord, "already managed",
		func(path string, _ func(string)) (result, error) {
			bin, migrateErr := g.binaryManager.MigrateBinary(path, dryRun)
			if len(bins) == 0 && errors.Is(migrateErr, manager.ErrBinaryAlreadyManaged) {
				return result{text: "already managed", unchanged: true}, nil
			}

			res := result{text: bin.Version.String(), planned: dryRun}

			return res, binaryError("migrating", filepath.Base(path), migrateErr)
		},
	)
}

// PinBinaries pins the given binaries to the Go binary directory. It returns an
// error if any of the binaries cannot be pinned.
func (g *Gobin) PinBinaries(ctx context.Context, kind model.Kind, bins ...model.Binary) error {
	getName := func(bin model.Binary) string { return bin.Name }

	return runWithProgress(ctx, g, 1, bins, getName, "pinned", "",
		func(bin model.Binary, _ func(string)) (result, error) {
			pinned, err := g.binaryManager.PinBinary(bin, kind)
			return result{text: pinned.Version.String()}, binaryError("pinning", bin.String(), err)
		},
	)
}

// PrintBinaryInfo prints the information of a binary. It returns an error if the
// binary cannot be found. If asJSON is true, it prints the information as JSON.
func (g *Gobin) PrintBinaryInfo(bin model.Binary, asJSON bool) error {
	info, err := g.binaryManager.BinaryInfo(
		filepath.Join(g.workspace.GoBinPath(), bin.String()),
	)
	if err != nil {
		return binaryError("getting info for", bin.String(), err)
	}

	info.Size, err = g.fs.FileSize(info.FullPath)
	if err != nil {
		return binaryError("getting info for", bin.String(), err)
	}

	if asJSON {
		return g.printJSON(info)
	}

	location := "not managed"
	if info.IsManaged {
		location = info.InstallPath
	}

	rows := [][]string{
		{info.Binary.Name + columnGap + info.Module.Version.String()},
		{""},
		{"Path", info.FullPath},
		{"Location", location},
		{"Pinned", cmp.Or(info.PinnedVersion.String(), "no")},
		{"Size", formatSize(info.Size)},
		{"Package", info.PackagePath},
		{"Module", info.Module.String()},
		{"Module Sum", cmp.Or(info.ModuleSum, "none")},
	}

	if info.CommitRevision != "" {
		commit := info.CommitRevision
		if info.CommitTime != "" {
			commit += " (" + info.CommitTime + ")"
		}
		rows = append(rows, []string{"Commit", commit})
	}

	rows = append(rows,
		[]string{"Go Version", info.GoVersion},
		[]string{"Platform", info.OS + "/" + info.Arch + "/" + info.Feature},
	)

	if len(info.Tags) > 0 {
		rows = append(rows, []string{"Build Tags", info.Tags.String()})
	}

	label := "Env Vars"
	for _, envVar := range info.EnvVars {
		rows = append(rows, []string{label, envVar})
		label = ""
	}

	for _, row := range rows {
		if len(row) > 1 {
			row[0] = g.colorize(row[0], "grey")
		}
	}

	return g.printRows(rows)
}

// PrintShortVersion prints the short version of a given binary. It prints the
// module version to the standard output (or another defined [io.Writer]), or an
// error if the binary cannot be found.
func (g *Gobin) PrintShortVersion(path string) error {
	binInfo, err := g.binaryManager.BinaryInfo(path)
	if err != nil {
		return err
	}

	fmt.Fprintln(g.stdOut, binInfo.Module.Version.String())

	return nil
}

// PrintVersion prints the version of a given binary. It prints the module
// version, Go version, OS, and architecture to the standard output (or another
// defined [io.Writer]), or an error if the binary cannot be found.
func (g *Gobin) PrintVersion(path string) error {
	binInfo, err := g.binaryManager.BinaryInfo(path)
	if err != nil {
		return err
	}

	fmt.Fprintf(
		g.stdOut,
		"%s (%s %s/%s)\n",
		binInfo.Module.Version.String(),
		binInfo.GoVersion,
		binInfo.OS,
		binInfo.Arch,
	)

	return nil
}

// PruneBinaries deletes the given binaries from the internal binary directory, or
// all of them, except the pinned ones. Before deleting all, it asks for
// confirmation and reads the answer from stdIn, unless it is nil. It returns an
// error if any of the binaries is not found or cannot be deleted. If dryRun is
// true, it only shows what it would delete.
func (g *Gobin) PruneBinaries(ctx context.Context, stdIn io.Reader, dryRun bool, bins ...model.Binary) error {
	pruneAll := len(bins) == 0

	paths, err := g.prunablePaths(bins)
	if err != nil {
		return err
	}

	if len(paths) == 0 {
		_, err = fmt.Fprintln(g.stdOut, "Nothing to prune")
		return err
	}

	if pruneAll && !dryRun && stdIn != nil {
		confirmed, confirmErr := g.confirmPrune(ctx, stdIn, paths)
		if confirmErr != nil || !confirmed {
			return confirmErr
		}
	}

	getName := func(path string) string { return model.NewBinaryFromString(filepath.Base(path)).Name }

	doneWord := "pruned"
	if dryRun {
		doneWord = "to prune"
	}

	return runWithProgress(ctx, g, 1, paths, getName, doneWord, "",
		func(path string, _ func(string)) (result, error) {
			bin := model.NewBinaryFromString(filepath.Base(path))
			res := result{text: bin.Version.String(), planned: dryRun}

			var pruneErr error
			if res.freed, pruneErr = g.fs.FileSize(path); errors.Is(pruneErr, os.ErrNotExist) {
				pruneErr = toolchain.ErrBinaryNotFound
			}

			if dryRun {
				res.text += columnGap + formatSize(res.freed)
			} else if pruneErr == nil {
				pruneErr = g.binaryManager.PruneBinary(path)
			}

			return res, binaryError("pruning", bin.String(), pruneErr)
		},
	)
}

// RebuildBinaries builds the installed version of the given binaries, or of all
// binaries in the Go binary directory, again. It skips binaries whose source code
// cannot be downloaded. It returns an error if any of the binaries cannot be
// rebuilt. The command runs in parallel, launching go routines to rebuild the
// binaries up to the given parallelism.
func (g *Gobin) RebuildBinaries(ctx context.Context, parallelism int, bins ...model.Binary) error {
	binPaths, err := g.binaryPaths(bins)
	if err != nil {
		return err
	}

	return runWithProgress(ctx, g, parallelism, binPaths, filepath.Base, "rebuilt", "skipped",
		func(path string, onProgress func(string)) (result, error) {
			bin, rebuildErr := g.binaryManager.RebuildBinary(ctx, path, onProgress)
			if errors.Is(rebuildErr, manager.ErrLocalBuild) || errors.Is(rebuildErr, manager.ErrCommitNotAvailable) {
				return result{text: rebuildErr.Error() + ", skipped", unchanged: true}, nil
			}

			return result{text: bin.Version.String()}, binaryError("rebuilding", filepath.Base(path), rebuildErr)
		},
	)
}

// ShowBinaryRepository shows the repository URL for a given binary. It prints
// the repository URL to the standard output (or another defined [io.Writer]), or
// an error if the binary cannot be found. If the open flag is set, it opens the
// repository URL in the default system browser.
func (g *Gobin) ShowBinaryRepository(ctx context.Context, bin model.Binary, open bool) error {
	repoURL, err := g.binaryManager.BinaryRepository(ctx, bin)
	if err != nil {
		return binaryError("getting repository for", bin.String(), err)
	}

	if open {
		if err = g.resource.Open(ctx, repoURL); err != nil {
			return fmt.Errorf("error opening %s: %w", repoURL, err)
		}

		return nil
	}

	fmt.Fprintln(g.stdOut, repoURL)
	return nil
}

// UninstallBinaries uninstalls the given binaries by removing them from the Go
// binary directory. The files of managed binaries are kept. It returns an error
// if any of the binaries cannot be found or removed.
func (g *Gobin) UninstallBinaries(ctx context.Context, bins ...model.Binary) error {
	return runWithProgress(ctx, g, 1, bins, model.Binary.String, "uninstalled", "",
		func(bin model.Binary, _ func(string)) (result, error) {
			managed, err := g.binaryManager.UninstallBinary(bin)
			if errors.Is(err, os.ErrNotExist) {
				err = toolchain.ErrBinaryNotFound
			}

			text := "file deleted"
			if managed.Name != "" {
				text = "link removed, to delete the file: gobin prune " + managed.String()
			}

			return result{text: text}, binaryError("uninstalling", bin.String(), err)
		},
	)
}

// UpgradeBinaries upgrades the given binaries or all binaries in the Go binary
// directory. If majorUpgrade is set, it upgrades the major version of the
// binaries. It returns an error if the binary directory cannot be determined or
// listed. The command runs in parallel, launching go routines to upgrade the
// binaries up to the given parallelism. If dryRun is true, it only shows what it
// would upgrade.
func (g *Gobin) UpgradeBinaries(
	ctx context.Context,
	majorUpgrade bool,
	dryRun bool,
	parallelism int,
	bins ...model.Binary,
) error {
	binPaths, err := g.binaryPaths(bins)
	if err != nil {
		return err
	}

	doneWord, upgrade := "upgraded", g.binaryManager.UpgradeBinary
	if dryRun {
		doneWord, upgrade = "to upgrade", g.checkUpgrade
	}

	return runWithProgress(ctx, g, parallelism, binPaths, filepath.Base, doneWord, "already up to date",
		func(path string, onProgress func(string)) (result, error) {
			info, upErr := upgrade(ctx, path, majorUpgrade, onProgress)
			if upErr != nil || !info.IsUpgradeAvailable {
				return result{unchanged: true}, binaryError("upgrading", filepath.Base(path), upErr)
			}

			return result{text: info.VersionChange(), planned: dryRun}, nil
		},
	)
}

// diagnosticReports diagnoses all binaries in the Go binary directory and returns
// their reports, sorted by name. The reports are nil if the binaries cannot be
// listed. If some of them cannot be diagnosed, it returns the reports of the others
// and an error.
func (g *Gobin) diagnosticReports(ctx context.Context, parallelism int) ([]model.DiagnosticReport, error) {
	bins, err := g.fs.ListBinaries(g.workspace.GoBinPath())
	if err != nil {
		return nil, err
	}

	brokenLinks, err := g.fs.ListBrokenLinks(g.workspace.GoBinPath())
	if err != nil {
		return nil, err
	}

	var (
		mutex   sync.Mutex
		reports = make([]model.DiagnosticReport, 0, len(bins)+len(brokenLinks))
	)

	for _, link := range brokenLinks {
		target, linkErr := g.fs.SymlinkTarget(link)
		if linkErr != nil {
			return nil, linkErr
		}

		reports = append(reports, newDiagnosticReport(
			model.BinaryDiagnostic{Name: filepath.Base(link), BrokenLink: target},
		))
	}

	err = runWithProgress(ctx, g, parallelism, bins, filepath.Base, "", "",
		func(bin string, onProgress func(string)) (result, error) {
			onProgress("checking")

			diag, binErr := g.binaryManager.DiagnoseBinary(ctx, bin)
			if errors.Is(binErr, toolchain.ErrNotGoBinary) {
				return result{}, nil
			} else if binErr != nil {
				return result{}, binaryError("diagnosing", filepath.Base(bin), binErr)
			}

			mutex.Lock()
			defer mutex.Unlock()
			reports = append(reports, newDiagnosticReport(diag))

			return result{}, nil
		},
	)

	slices.SortFunc(reports, func(a, b model.DiagnosticReport) int { return strings.Compare(a.Name, b.Name) })

	return reports, err
}

// fixBinaries runs the command that may solve the issues of each binary, if any,
// and replaces its report with one of the issues that remain. If quiet is true, it
// does not print what it does.
func (g *Gobin) fixBinaries(
	ctx context.Context,
	quiet bool,
	parallelism int,
	reports []model.DiagnosticReport,
) error {
	var fixable []int
	for i, report := range reports {
		if fixAction(report) != "" {
			fixable = append(fixable, i)
		}
	}

	if len(fixable) == 0 {
		return nil
	}

	printer := *g
	if quiet {
		printer.stdOut, printer.isTerminal = io.Discard, false
	}

	err := runWithProgress(ctx, &printer, parallelism, fixable,
		func(i int) string { return reports[i].Name }, "changed", "",
		func(i int, onProgress func(string)) (result, error) {
			name, action := reports[i].Name, fixAction(reports[i])
			path := filepath.Join(g.workspace.GoBinPath(), name)

			text, err := g.fixBinary(ctx, path, action, onProgress)
			if err != nil {
				return result{}, binaryError("fixing", name, err)
			}

			report := model.DiagnosticReport{Name: name, Issues: []model.Issue{}}
			if action != uninstallAction {
				onProgress("checking")

				diag, diagErr := g.binaryManager.DiagnoseBinary(ctx, path)
				if diagErr != nil {
					return result{}, binaryError("diagnosing", name, diagErr)
				}
				report = newDiagnosticReport(diag)
			}

			report.Applied = "gobin " + action + " " + name
			reports[i] = report

			return result{text: text}, nil
		},
	)

	// Separates the changes from the report.
	fmt.Fprintln(printer.stdOut)

	return err
}

// fixBinary runs an action on a binary and returns what changed.
func (g *Gobin) fixBinary(
	ctx context.Context,
	path, action string,
	onProgress func(status string),
) (string, error) {
	switch action {
	case upgradeAction:
		info, err := g.binaryManager.UpgradeBinary(ctx, path, false, onProgress)
		return info.VersionChange(), err
	case rebuildAction:
		_, err := g.binaryManager.RebuildBinary(ctx, path, onProgress)
		return "rebuilt", err
	case migrateAction:
		_, err := g.binaryManager.MigrateBinary(path, false)
		return "migrated", err
	default:
		_, err := g.binaryManager.UninstallBinary(model.NewBinaryFromString(filepath.Base(path)))
		return "broken link removed", err
	}
}

// prunablePaths returns the paths of the given managed binaries, or of all of
// them if none is given, except the pinned ones.
func (g *Gobin) prunablePaths(bins []model.Binary) ([]string, error) {
	if len(bins) == 0 {
		binPaths, err := g.fs.ListBinaries(g.workspace.InternalBinPath())
		if err != nil {
			return nil, err
		}

		for _, path := range binPaths {
			bin := model.NewBinaryFromString(filepath.Base(path))
			bins = append(bins, model.NewBinary(bin.Name, model.NewLatestVersion(), bin.Extension))
		}

		bins = slices.Compact(bins)
	}

	var paths []string
	for _, bin := range bins {
		binPaths, err := g.binaryManager.PrunablePaths(bin)
		if errors.Is(err, toolchain.ErrBinaryNotFound) {
			// It is reported with the results of the other binaries.
			binPaths = []string{filepath.Join(g.workspace.InternalBinPath(), bin.String())}
		} else if err != nil {
			return nil, err
		}

		paths = append(paths, binPaths...)
	}

	slices.Sort(paths)

	return slices.Compact(paths), nil
}

// checkUpgrade returns the old and new versions of a binary, like an upgrade, but
// without changing it.
func (g *Gobin) checkUpgrade(
	ctx context.Context,
	path string,
	majorUpgrade bool,
	onProgress func(status string),
) (model.BinaryUpgradeInfo, error) {
	onProgress("checking for updates")

	info, err := g.binaryManager.BinaryInfo(path)
	if err != nil {
		return model.BinaryUpgradeInfo{}, err
	}

	return g.binaryManager.BinaryUpgradeInfo(ctx, info, majorUpgrade)
}

// confirmPrune shows the binaries to delete and asks for confirmation. It stops
// waiting for the answer if the context is canceled.
func (g *Gobin) confirmPrune(ctx context.Context, stdIn io.Reader, paths []string) (bool, error) {
	var total int64
	rows := [][]string{{"These binaries will be deleted:"}}
	for _, path := range paths {
		size, err := g.fs.FileSize(path)
		if err != nil {
			return false, err
		}

		total += size
		bin := model.NewBinaryFromString(filepath.Base(path))
		rows = append(rows, []string{columnGap + bin.Name, bin.Version.String(), fmt.Sprintf("%8s", formatSize(size))})
	}

	if err := g.printRows(rows); err != nil {
		return false, err
	}

	noun := "binaries"
	if len(paths) == 1 {
		noun = "binary"
	}
	fmt.Fprintf(g.stdOut, "\nDelete %d %s (%s)? [y/N] ", len(paths), noun, formatSize(total))

	answers := make(chan string, 1)
	go func() {
		answer, _ := bufio.NewReader(stdIn).ReadString('\n')
		answers <- strings.ToLower(strings.TrimSpace(answer))
	}()

	select {
	case <-ctx.Done():
		return false, ctx.Err()
	case answer := <-answers:
		if answer == "y" || answer == "yes" {
			return true, nil
		}

		_, err := fmt.Fprintln(g.stdOut, "Nothing deleted")
		return false, err
	}
}

// binaryPaths returns the paths of the given binaries in the Go binary
// directory, or of all binaries in it if none is given.
func (g *Gobin) binaryPaths(bins []model.Binary) ([]string, error) {
	goBinPath := g.workspace.GoBinPath()
	if len(bins) == 0 {
		return g.fs.ListBinaries(goBinPath)
	}

	binPaths := make([]string, 0, len(bins))
	for _, bin := range bins {
		binPaths = append(binPaths, filepath.Join(goBinPath, bin.String()))
	}

	return binPaths, nil
}

// printDiagnostics prints the report of the doctor command. The Go binary
// directory missing in PATH affects all binaries, so it is reported only once.
func (g *Gobin) printDiagnostics(ctx context.Context, reports []model.DiagnosticReport) error {
	var rows [][]string
	var notInPath bool
	var withIssues, incomplete int

	for _, report := range reports {
		issues := slices.DeleteFunc(
			slices.Clone(report.Issues),
			func(i model.Issue) bool { return i.Type == notInPathIssue },
		)
		notInPath = notInPath || len(issues) < len(report.Issues)
		report.Issues = issues

		symbol := g.colorize("?", "grey")
		if len(report.Issues) > 0 {
			withIssues++
			symbol = g.colorize("✗", "red")
		}
		if len(report.FailedChecks) > 0 {
			incomplete++
		}

		if len(report.Issues) > 0 || len(report.FailedChecks) > 0 {
			rows = append(rows, []string{strings.TrimSpace(symbol + " " + report.Name + columnGap + report.Version)})
			rows = append(rows, g.diagnosticRows(ctx, report)...)
		}
	}

	if notInPath {
		rows = slices.Insert(rows, 0, []string{
			g.colorize("✗", "red") + " " + g.workspace.GoBinPath() + " is not in PATH",
		})
	}

	if len(rows) > 0 {
		rows = append(rows, []string{""})
	}

	summary := fmt.Sprintf("%d binaries checked, %d with issues", len(reports), withIssues)
	if incomplete > 0 {
		summary += fmt.Sprintf(", %d not fully checked", incomplete)
	}

	return g.printRows(append(rows, []string{summary}))
}

// diagnosticRows returns a row for each issue of a binary, with the details
// and the command that may solve it, if any.
func (g *Gobin) diagnosticRows(ctx context.Context, report model.DiagnosticReport) [][]string {
	var rows [][]string
	for _, issue := range report.Issues {
		row := []string{"    " + strings.ReplaceAll(issue.Type, "-", " "), issue.Details}
		if issue.Command != "" {
			row = append(row, g.colorize(issue.Command, "green"))
		}
		rows = append(rows, row)

		for _, path := range issue.Paths {
			rows = append(rows, []string{"", path})
		}

		for _, line := range vulnerabilityLines(ctx, issue.Vulnerabilities) {
			rows = append(rows, []string{"", line})
		}
	}

	for _, failure := range report.FailedChecks {
		rows = append(rows, []string{"    not checked", strings.ReplaceAll(failure, "\n", " ")})
	}

	return rows
}

// printJSON prints a value as JSON.
func (g *Gobin) printJSON(value any) error {
	encoder := json.NewEncoder(g.stdOut)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")

	return encoder.Encode(value)
}

// printRows prints rows with aligned columns. The last cell of a row can have
// any length, as it does not change the width of its column.
func (g *Gobin) printRows(rows [][]string) error {
	widths := map[int]int{}
	for _, row := range rows {
		for i, cell := range row[:len(row)-1] {
			if width := ansi.StringWidth(cell); width <= maxColumnWidth {
				widths[i] = max(widths[i], width)
			}
		}
	}

	var output strings.Builder
	for _, row := range rows {
		var line strings.Builder
		for i, cell := range row {
			padding := max(0, widths[i]-ansi.StringWidth(cell))
			line.WriteString(cell + strings.Repeat(" ", padding) + columnGap)
		}
		output.WriteString(strings.TrimRight(line.String(), " ") + "\n")
	}

	_, err := io.WriteString(g.stdOut, output.String())
	return err
}

// colorize colorizes a given string with a given color, if colors are used.
func (g *Gobin) colorize(s, color string) string {
	if !g.useColors {
		return s
	}

	colors := map[string]string{
		"red":   "\033[31m",
		"green": "\033[32m",
		"grey":  "\033[90m",
		"reset": "\033[0m",
	}
	return colors[color] + s + colors["reset"]
}

// forEach calls a function for each item, with up to the given number of calls in
// parallel. It returns the errors of all calls, in the order of the items.
func forEach[T any](parallelism int, items []T, call func(T) error) error {
	grp := new(errgroup.Group)
	grp.SetLimit(parallelism)

	errs := make([]error, len(items))
	for i, item := range items {
		grp.Go(func() error {
			errs[i] = call(item)
			return nil
		})
	}

	_ = grp.Wait()

	return errors.Join(errs...)
}

// binaryError adds the binary and the action that failed to an error. It returns
// nil if there is no error.
func binaryError(action, name string, err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, toolchain.ErrBinaryNotFound):
		return fmt.Errorf("binary %q not found", name)
	case errors.Is(err, manager.ErrBinaryAlreadyManaged):
		return fmt.Errorf("binary %q already managed", name)
	default:
		return fmt.Errorf("error %s binary %q: %w", action, name, err)
	}
}

// installError adds the package to an installation error, and how to solve it if
// possible. It returns nil if there is no error.
func installError(pkg model.Package, err error) error {
	if err == nil {
		return nil
	}

	var remedyMsg string
	if nameErr, ok := errors.AsType[*manager.NameTakenError](err); ok {
		remedyMsg = fmt.Sprintf("\n   To use another name: gobin install %s --name <name>", pkg)
		if nameErr.Package != "" {
			remedyMsg += fmt.Sprintf("\n   To replace it: gobin uninstall %[1]s, then gobin prune %[1]s", nameErr.Name)
		}
	}

	if _, ok := errors.AsType[*manager.LinkConflictError](err); ok {
		remedyMsg = "\n   " + linkConflictRemedy
	}

	return fmt.Errorf("error installing package %q: %w%s", pkg, err, remedyMsg)
}

// checkLinkConflicts checks if two packages need the same link, as far as that
// is known before the installation.
func checkLinkConflicts(packages []model.Package, kind model.Kind) error {
	links := map[string]model.Package{}

	for _, pkg := range packages {
		link, known := pkg.LinkName(pkg.BinaryName(), kind)
		if !known {
			continue
		}

		other, found := links[link]
		if !found {
			links[link] = pkg
			continue
		}

		remedy := linkConflictRemedy
		if !pkg.IsSameTool(other) {
			remedy = "Install one of them separately with another name: --name <name>"
		}

		return fmt.Errorf("%s and %s would both be linked as %q\n   %s", other, pkg, link, remedy)
	}

	return nil
}

// parseExportedFile parses an exported file, which is JSON if it starts with a list.
// Two binaries cannot have the same link.
func parseExportedFile(file io.Reader) ([]model.ExportedBinary, error) {
	content, err := io.ReadAll(file)
	if err != nil {
		return nil, err
	}

	content = decodeText(content)

	parse := parseExportedLines
	if bytes.HasPrefix(bytes.TrimSpace(content), []byte("[")) {
		parse = parseExportedJSON
	}

	binaries, err := parse(content)
	if err != nil {
		return nil, err
	}

	links := map[string]model.Package{}
	for _, bin := range binaries {
		link, known := bin.LinkName()
		if !known {
			continue
		}

		if other, ok := links[link]; ok {
			return nil, fmt.Errorf("%s and %s would both be linked as %q", other, bin.Package, link)
		}
		links[link] = bin.Package
	}

	return binaries, nil
}

// decodeText returns a text file as UTF-8, without the byte order mark that some
// programs add. Windows PowerShell 5.1 saves the output of a command as UTF-16.
func decodeText(content []byte) []byte {
	content = bytes.TrimPrefix(content, []byte("\xef\xbb\xbf"))

	text, ok := bytes.CutPrefix(content, []byte("\xff\xfe"))
	if !ok {
		return content
	}

	const unitSize = 2
	units := make([]uint16, len(text)/unitSize)
	for i := range units {
		units[i] = binary.LittleEndian.Uint16(text[unitSize*i:])
	}

	return []byte(string(utf16.Decode(units)))
}

// parseExportedLines parses a binary in each line, ignoring comments.
func parseExportedLines(content []byte) ([]model.ExportedBinary, error) {
	var binaries []model.ExportedBinary
	for i, line := range strings.Split(string(content), "\n") {
		line, _, _ = strings.Cut(line, "#")
		if strings.TrimSpace(line) == "" {
			continue
		}

		bin, err := model.ParseExportedBinary(line)
		if err != nil {
			return nil, fmt.Errorf("line %d: %w", i+1, err)
		}

		binaries = append(binaries, bin)
	}

	return binaries, nil
}

// parseExportedJSON parses a list of binaries. The version and the kind are
// optional, as in the install command. Unknown fields are errors, because the list can come from
// another command.
func parseExportedJSON(content []byte) ([]model.ExportedBinary, error) {
	decoder := json.NewDecoder(bytes.NewReader(content))
	decoder.DisallowUnknownFields()

	var binaries []model.ExportedBinary
	if err := decoder.Decode(&binaries); err != nil {
		return nil, fmt.Errorf("invalid JSON: %w", err)
	}

	for i := range binaries {
		binaries[i].Version = cmp.Or(binaries[i].Version, model.NewLatestVersion())
		binaries[i].Kind = cmp.Or(binaries[i].Kind, model.KindLatest)
		if err := binaries[i].Validate(); err != nil {
			return nil, fmt.Errorf("item %d: %w", i+1, err)
		}
	}

	return binaries, nil
}

// fixAction returns the action that may solve most issues of a binary, or empty if
// there is none. One is enough: an upgrade also builds with the current version of
// Go, and both an upgrade and a rebuild make the binary managed.
func fixAction(report model.DiagnosticReport) string {
	for _, action := range []string{uninstallAction, upgradeAction, rebuildAction, migrateAction} {
		if slices.ContainsFunc(report.Issues, func(i model.Issue) bool { return i.Action == action }) {
			return action
		}
	}

	return ""
}

// newDiagnosticReport creates the report for the diagnostic of a binary. Each
// issue has the command that may solve it, if any.
func newDiagnosticReport(diag model.BinaryDiagnostic) model.DiagnosticReport {
	issues := []model.Issue{}
	add := func(found bool, issueType, details, action string) {
		if !found {
			return
		}

		issue := model.Issue{Type: issueType, Details: details, Action: action}
		if action != "" {
			issue.Command = "gobin " + action + " " + diag.Name
		}
		issues = append(issues, issue)
	}

	var rebuild, rebuildOldGo, upgrade string
	if diag.IsRebuildable {
		rebuild = rebuildAction
		// With a newer version of Go, the module may need it, so nothing would change.
		if version.Compare(diag.GoVersion.Actual, diag.GoVersion.Expected) < 0 {
			rebuildOldGo = rebuild
		}
	}
	if diag.HasUpgrade {
		upgrade = upgradeAction
	}

	add(diag.BrokenLink != "", "broken-link", diag.BrokenLink+" does not exist", uninstallAction)
	add(diag.NotInPath, notInPathIssue, "its directory is not in PATH", "")
	if len(diag.DuplicatesInPath) > 0 {
		issues = append(issues, model.Issue{
			Type:    "duplicated",
			Details: "found more than once in PATH, the first one is used",
			Paths:   diag.DuplicatesInPath,
		})
	}
	add(diag.IsNotManaged, "not-managed", "gobin cannot switch its versions", migrateAction)
	add(diag.IsPseudoVersion, "pseudo-version", "built from a commit, not from a release", "")
	add(diag.NotBuiltWithGoModules, "no-modules", "built without Go modules (GO111MODULE=off)", "")
	add(diag.IsOrphaned, "local-build", "likely built from local source code", "")
	add(diag.GoVersion.Actual != diag.GoVersion.Expected, "go-version",
		"built with "+diag.GoVersion.Actual+", not "+diag.GoVersion.Expected, rebuildOldGo)
	add(diag.Platform.Actual != diag.Platform.Expected, "platform",
		"built for "+diag.Platform.Actual+", not "+diag.Platform.Expected, rebuild)
	add(diag.Retracted != "", "retracted", diag.Retracted, upgrade)
	add(diag.Deprecated != "", "deprecated", diag.Deprecated, "")

	if count := len(diag.Vulnerabilities); count > 0 {
		details := "1 known vulnerability"
		if count > 1 {
			details = fmt.Sprintf("%d known vulnerabilities", count)
		}

		// An upgrade also builds with the current Go version.
		action := upgrade
		inStdlib := slices.ContainsFunc(diag.Vulnerabilities, func(v model.Vulnerability) bool { return v.InStdlib })
		if action == "" && inStdlib {
			action = rebuildOldGo
		}

		add(true, "vulnerable", details, action)
		issues[len(issues)-1].Vulnerabilities = diag.Vulnerabilities
	}

	report := model.DiagnosticReport{Name: diag.Name, Version: diag.Version, Issues: issues}
	for _, err := range diag.FailedChecks {
		report.FailedChecks = append(report.FailedChecks, err.Error())
	}

	return report
}

// vulnerabilityLines returns the first vulnerabilities in a single line, or
// each of them with its link if the output is verbose.
func vulnerabilityLines(ctx context.Context, vulns []model.Vulnerability) []string {
	if len(vulns) == 0 {
		return nil
	}

	var ids, lines []string
	for _, vuln := range vulns {
		ids = append(ids, vuln.ID)
		lines = append(lines, vuln.ID+columnGap+vuln.URL)
	}

	if slog.Default().Enabled(ctx, slog.LevelInfo) {
		return lines
	}

	if len(ids) <= maxVulnerabilities {
		return []string{strings.Join(ids, ", ")}
	}

	return []string{fmt.Sprintf(
		"%s and %d more (see all with --verbose)",
		strings.Join(ids[:maxVulnerabilities], ", "), len(ids)-maxVulnerabilities,
	)}
}

// formatSize formats a number of bytes to show to the user.
func formatSize(size int64) string {
	const megabyte = 1_000_000

	return fmt.Sprintf("%.1f MB", float64(size)/megabyte)
}
