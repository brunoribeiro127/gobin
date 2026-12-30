package gobin

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"text/template"

	"golang.org/x/sync/errgroup"

	"github.com/brunoribeiro127/gobin/internal/manager"
	"github.com/brunoribeiro127/gobin/internal/model"
	"github.com/brunoribeiro127/gobin/internal/system"
	"github.com/brunoribeiro127/gobin/internal/toolchain"
)

const (
	// linkConflictRemedy tells how to install several versions of a binary.
	linkConflictRemedy = "To install several versions, give each its own link: --kind major or --kind minor"

	// doctorTemplate is the template for the doctor command.
	doctorTemplate = `{{- range .Diags -}}
🛠️  {{ .Name }}
    {{- if .BrokenLink }}
    ❗ broken link: {{ .BrokenLink }} does not exist
    {{- end }}
    {{- if .NotInPath }}
    ❗ not in PATH
    {{- end }}
    {{- if .DuplicatesInPath }}
    ❗ duplicated in PATH:
        {{- range .DuplicatesInPath }}
        • {{ . }}
        {{- end }}
    {{- end }}
	{{- if .IsNotManaged }}
    ❗ not managed by gobin
    {{- end }}
    {{- if .IsPseudoVersion }}
    ❗ pseudo-version
    {{- end }}
    {{- if .NotBuiltWithGoModules }}
    ❗ built without Go modules (GO111MODULE=off)
    {{- end }}
    {{- if .IsOrphaned }}
    ❗ orphaned: unknown source, likely built locally
    {{- end }}
	{{- if ne .GoVersion.Actual .GoVersion.Expected }}
    ❗ go version mismatch: expected {{ .GoVersion.Expected }}, actual {{ .GoVersion.Actual }}
    {{- end }}
    {{- if ne .Platform.Actual .Platform.Expected }}
    ❗ platform mismatch: expected {{ .Platform.Expected }}, actual {{ .Platform.Actual }}
    {{- end }}
    {{- if .Retracted }}
    ❗ retracted module version: {{ .Retracted }}
    {{- end }}
    {{- if .Deprecated }}
    ❗ deprecated module: {{ .Deprecated }}
    {{- end }}
    {{- if .Vulnerabilities }}
    ❗ found {{ len .Vulnerabilities }} {{if gt (len .Vulnerabilities) 1}}vulnerabilities{{else}}vulnerability{{end}}:
        {{- range .Vulnerabilities }}
        • {{ .ID }} ({{ .URL }})
        {{- end }}
    {{- end }}
    {{- range .FailedChecks }}
    ❔ {{ . }}
    {{- end }}
{{end -}}
{{- if .Diags }}
{{""}}
{{- end -}}
{{ .Total }} binaries checked, {{ .WithIssues }} with issues{{ if .Incomplete }}, {{ .Incomplete }} not fully checked{{ end }}
`

	// infoTemplate is the template for the info command.
	infoTemplate = `Path          {{.FullPath}}
Location      {{if eq .FullPath .InstallPath}}<unmanaged>{{else}}{{.InstallPath}}{{end}}
Package       {{.PackagePath}}
Module        {{.Module.String}}
Module Sum    {{if .ModuleSum}}{{.ModuleSum}}{{else}}<none>{{end}}
{{- if .CommitRevision}}
Commit        {{.CommitRevision}}{{if .CommitTime}} ({{.CommitTime}}){{end}}
{{- end}}
Go Version    {{.GoVersion}}
Platform      {{.OS}}/{{.Arch}}/{{.Feature}}
Env Vars      {{range $index, $env := .EnvVars}}{{if eq $index 0}}{{$env}}{{else}}
              {{$env}}{{end}}{{end}}
`

	// listInstalledTemplate is the template for the list command for installed
	// binaries.
	listInstalledTemplate = `{{printf "%-*s" $.NameWidth "Name"}} → {{printf "%-*s" $.ModulePathWidth "Module"}} @ {{printf "%-*s" $.ModuleVersionWidth "Version"}}
{{repeat "-" (add $.NameWidth $.ModulePathWidth $.ModuleVersionWidth 6)}}
{{range .Binaries -}}
{{if .IsManaged}}{{color (printf "%-*s" $.NameWidth .Binary.Name) "green"}}{{else}}{{printf "%-*s" $.NameWidth .Binary.Name}}{{end}} → {{printf "%-*s" $.ModulePathWidth .Module.Path}} @ {{printf "%-*s" $.ModuleVersionWidth .Module.Version.String}}
{{end -}}
`

	// listManagedTemplate is the template for the list command for managed
	// binaries.
	listManagedTemplate = `{{printf "%-*s" $.NameWidth "Name"}} → {{printf "%-*s" $.ModulePathWidth "Module"}} @ {{printf "%-*s" $.ModuleVersionWidth "Version"}}
{{repeat "-" (add $.NameWidth $.ModulePathWidth $.ModuleVersionWidth 6)}}
{{range .Binaries -}}
{{if .IsPinned}}{{color (printf "%-*s" $.NameWidth .Binary.Name) "green"}}{{else}}{{printf "%-*s" $.NameWidth .Binary.Name}}{{end}} → {{printf "%-*s" $.ModulePathWidth .Module.Path}} @ {{printf "%-*s" $.ModuleVersionWidth .Module.Version.String}}
{{end -}}
`

	// outdatedTemplate is the template for the outdated command.
	outdatedTemplate = `{{printf "%-*s" $.NameWidth "Name"}} → {{printf "%-*s" $.ModulePathWidth "Module"}} @ {{printf "%-*s" $.ModuleVersionWidth "Current"}} ↑ {{printf "%-*s" $.LatestVersionWidth "Latest"}}
{{repeat "-" (add $.NameWidth $.ModulePathWidth $.ModuleVersionWidth $.LatestVersionWidth 9)}}
{{range .Binaries -}}
{{printf "%-*s" $.NameWidth .Binary.Name}} → {{printf "%-*s" $.ModulePathWidth .Module.Path}} @ {{color (printf "%-*s" $.ModuleVersionWidth .Module.Version.String) "red"}} ↑ {{color (printf "%-*s" $.LatestVersionWidth .LatestModule.Version.String) "green"}}
{{end -}}
`
)

// Gobin is an application that manages Go binaries.
type Gobin struct {
	binaryManager manager.BinaryManager
	fs            system.FileSystem
	resource      system.Resource
	stdErr        io.Writer
	stdOut        io.Writer
	workspace     system.Workspace
}

// NewGobin creates a new Gobin application.
func NewGobin(
	binaryManager manager.BinaryManager,
	fs system.FileSystem,
	resource system.Resource,
	stdErr io.Writer,
	stdOut io.Writer,
	workspace system.Workspace,
) *Gobin {
	return &Gobin{
		binaryManager: binaryManager,
		fs:            fs,
		resource:      resource,
		stdErr:        stdErr,
		stdOut:        stdOut,
		workspace:     workspace,
	}
}

// DiagnoseBinaries diagnoses issues in all binaries in the Go binary directory.
// It prints a template with the diagnostic results to the standard output (or
// another defined [io.Writer]), or an error if the binary directory cannot be
// determined or listed. The command runs in parallel, launching go routines to
// diagnose binaries up to the given parallelism.
func (g *Gobin) DiagnoseBinaries(ctx context.Context, parallelism int) error {
	bins, err := g.fs.ListBinaries(g.workspace.GetGoBinPath())
	if err != nil {
		return err
	}

	brokenLinks, err := g.fs.ListBrokenLinks(g.workspace.GetGoBinPath())
	if err != nil {
		return err
	}

	var (
		mutex sync.Mutex
		diags = make([]model.BinaryDiagnostic, 0, len(bins)+len(brokenLinks))
		grp   = new(errgroup.Group)
	)

	grp.SetLimit(parallelism)

	for _, link := range brokenLinks {
		target, linkErr := g.fs.GetSymlinkTarget(link)
		if linkErr != nil {
			return linkErr
		}

		diags = append(diags, model.BinaryDiagnostic{Name: filepath.Base(link), BrokenLink: target})
	}

	for _, bin := range bins {
		grp.Go(func() error {
			diag, diagErr := g.binaryManager.DiagnoseBinary(ctx, bin)
			if errors.Is(diagErr, toolchain.ErrNotGoBinary) {
				return nil
			} else if diagErr != nil {
				fmt.Fprintf(g.stdErr, "❌ error diagnosing binary %q\n", filepath.Base(bin))
				return diagErr
			}

			mutex.Lock()
			diags = append(diags, diag)
			mutex.Unlock()

			return errors.Join(diag.FailedChecks...)
		})
	}

	waitErr := grp.Wait()

	if err = g.printBinaryDiagnostics(diags); err != nil {
		return err
	}

	return waitErr
}

// InstallPackages installs the given packages. If name is not empty, the binary
// gets that name instead of the default one, which only works for a single
// package. It returns an error if any of the packages cannot be installed, or if
// two of them need the same link. The command runs in parallel, launching go
// routines to install the packages up to the given parallelism.
func (g *Gobin) InstallPackages(
	ctx context.Context,
	parallelism int,
	name string,
	kind model.Kind,
	packages ...model.Package,
) error {
	packages = slices.Clone(packages)
	slices.SortFunc(packages, func(a, b model.Package) int { return strings.Compare(a.String(), b.String()) })
	packages = slices.Compact(packages)

	if err := checkLinkConflicts(packages, kind); err != nil {
		fmt.Fprintf(g.stdErr, "❌ %s\n", err)
		return err
	}

	grp := new(errgroup.Group)
	grp.SetLimit(parallelism)

	for _, pkg := range packages {
		grp.Go(func() error {
			err := g.binaryManager.InstallPackage(ctx, pkg, name, kind)
			g.printInstallError(pkg, err)

			return err
		})
	}

	return grp.Wait()
}

// ListBinaries lists all binaries in the Go binary directory, or if managed is
// true, it lists all binaries in the internal binary directory. It prints a
// template with the binaries to the standard output (or another defined
// [io.Writer]), or an error if the binary directory cannot be determined or
// listed.
func (g *Gobin) ListBinaries(managed bool) error {
	binInfos, err := g.binaryManager.GetAllBinaryInfos(managed)
	if err != nil {
		return err
	}

	return g.printBinaries(binInfos, managed)
}

// ListOutdatedBinaries lists all outdated binaries in the Go binary directory.
// It prints a template with the outdated binaries to the standard output (or
// another defined [io.Writer]), or an error if the binary directory cannot be
// determined or listed. The command runs in parallel, launching go routines to
// check the upgrade information of the binaries up to the given parallelism.
func (g *Gobin) ListOutdatedBinaries(
	ctx context.Context,
	checkMajor bool,
	parallelism int,
) error {
	binInfos, err := g.binaryManager.GetAllBinaryInfos(false)
	if err != nil {
		return err
	}

	var (
		mutex    sync.Mutex
		outdated = make([]model.BinaryUpgradeInfo, 0, len(binInfos))
		grp      = new(errgroup.Group)
	)

	grp.SetLimit(parallelism)

	for _, info := range binInfos {
		grp.Go(func() error {
			binUpInfo, infoErr := g.binaryManager.GetBinaryUpgradeInfo(
				ctx, info, checkMajor,
			)
			if errors.Is(infoErr, toolchain.ErrBinaryBuiltWithoutGoModules) {
				return nil
			} else if infoErr != nil {
				return infoErr
			}

			if binUpInfo.IsUpgradeAvailable {
				mutex.Lock()
				outdated = append(outdated, binUpInfo)
				mutex.Unlock()
			}

			return nil
		})
	}

	waitErr := grp.Wait()

	if len(outdated) == 0 {
		if waitErr == nil {
			fmt.Fprintln(g.stdOut, "✅ All binaries are up to date")
			return nil
		}

		return waitErr
	}

	if err = g.printOutdatedBinaries(outdated); err != nil {
		return err
	}

	return waitErr
}

// MigrateBinaries migrates the given binaries to be managed internally. It
// returns an error if any of the binaries cannot be migrated due to the binary
// being not found or the binary being already managed or any other error.
func (g *Gobin) MigrateBinaries(bins ...model.Binary) error {
	var err error
	var binPaths []string

	goBinPath := g.workspace.GetGoBinPath()

	if len(bins) == 0 {
		binPaths, err = g.fs.ListBinaries(goBinPath)
		if err != nil {
			return err
		}
	} else {
		for _, bin := range bins {
			binPaths = append(binPaths, filepath.Join(goBinPath, bin.String()))
		}
	}

	for _, path := range binPaths {
		if migrateErr := g.binaryManager.MigrateBinary(path); migrateErr != nil {
			switch {
			case errors.Is(migrateErr, manager.ErrBinaryAlreadyManaged):
				fmt.Fprintf(g.stdErr, "❌ binary %q already managed\n", filepath.Base(path))
			case errors.Is(migrateErr, toolchain.ErrBinaryNotFound):
				fmt.Fprintf(g.stdErr, "❌ binary %q not found\n", filepath.Base(path))
			default:
				fmt.Fprintf(g.stdErr, "❌ error migrating binary %q: %s\n", filepath.Base(path), migrateErr)
			}

			err = migrateErr
			continue
		}
	}

	return err
}

// PinBinaries pins the given binaries to the Go binary directory. It returns an
// error if any of the binaries cannot be pinned.
func (g *Gobin) PinBinaries(kind model.Kind, bins ...model.Binary) error {
	var errs []error
	for _, bin := range bins {
		err := g.binaryManager.PinBinary(bin, kind)
		if errors.Is(err, toolchain.ErrBinaryNotFound) {
			fmt.Fprintf(g.stdErr, "❌ binary %q not found\n", bin.String())
		} else if err != nil {
			fmt.Fprintf(g.stdErr, "❌ error pinning binary %q: %s\n", bin.String(), err)
		}

		errs = append(errs, err)
	}

	return errors.Join(errs...)
}

// PrintBinaryInfo prints the binary info for a given binary. It prints a
// template with the binary info to the standard output (or another defined
// [io.Writer]), or an error if the binary cannot be found.
func (g *Gobin) PrintBinaryInfo(bin model.Binary) error {
	binInfo, err := g.binaryManager.GetBinaryInfo(
		filepath.Join(g.workspace.GetGoBinPath(), bin.String()),
	)
	if err != nil {
		if errors.Is(err, toolchain.ErrBinaryNotFound) {
			fmt.Fprintf(g.stdErr, "❌ binary %q not found\n", bin.String())
		} else {
			fmt.Fprintf(g.stdErr, "❌ error getting info for binary %q\n", bin.String())
		}

		return err
	}

	tmplParsed := template.Must(template.New("info").Parse(infoTemplate))
	if err = tmplParsed.Execute(g.stdOut, binInfo); err != nil {
		slog.Default().Error("error executing template", "template", tmplParsed.Name(), "err", err)
		return err
	}

	return nil
}

// PrintShortVersion prints the short version of a given binary. It prints the
// module version to the standard output (or another defined [io.Writer]), or an
// error if the binary cannot be found.
func (g *Gobin) PrintShortVersion(path string) error {
	binInfo, err := g.binaryManager.GetBinaryInfo(path)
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
	binInfo, err := g.binaryManager.GetBinaryInfo(path)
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

// PruneBinaries prunes the given binaries or the whole internal binary
// directory. It returns an error if the binary directory cannot be determined
// or listed, or if any of the binaries is not found or cannot be pruned.
func (g *Gobin) PruneBinaries(bins ...model.Binary) error {
	if len(bins) == 0 {
		binPaths, err := g.fs.ListBinaries(g.workspace.GetInternalBinPath())
		if err != nil {
			return err
		}

		for _, path := range binPaths {
			bin := model.NewBinaryFromString(filepath.Base(path))
			bins = append(bins, model.NewBinaryFromString(bin.Name+bin.Extension))
		}

		bins = slices.Compact(bins)
	}

	var errs []error
	for _, bin := range bins {
		err := g.binaryManager.PruneBinary(bin)
		if errors.Is(err, toolchain.ErrBinaryNotFound) {
			fmt.Fprintf(g.stdErr, "❌ binary %q not found\n", bin)
		} else if err != nil {
			fmt.Fprintf(g.stdErr, "❌ error pruning binary %q: %s\n", bin, err)
		}

		errs = append(errs, err)
	}

	return errors.Join(errs...)
}

// RebuildBinaries builds the installed version of the given binaries, or of all
// binaries in the Go binary directory, again. It skips binaries built from local
// source code. It returns an error if any of the binaries cannot be rebuilt. The
// command runs in parallel, launching go routines to rebuild the binaries up to
// the given parallelism.
func (g *Gobin) RebuildBinaries(ctx context.Context, parallelism int, bins ...model.Binary) error {
	binPaths, err := g.getBinaryPaths(bins)
	if err != nil {
		return err
	}

	grp := new(errgroup.Group)
	grp.SetLimit(parallelism)

	for _, bin := range binPaths {
		grp.Go(func() error {
			name := filepath.Base(bin)
			rebuildErr := g.binaryManager.RebuildBinary(ctx, bin)

			switch {
			case errors.Is(rebuildErr, manager.ErrLocalBuild):
				fmt.Fprintf(g.stdErr, "⚠️  binary %q was built from local source code, rebuild skipped\n", name)
				return nil
			case errors.Is(rebuildErr, toolchain.ErrBinaryNotFound):
				fmt.Fprintf(g.stdErr, "❌ binary %q not found\n", name)
			case rebuildErr != nil:
				fmt.Fprintf(g.stdErr, "❌ error rebuilding binary %q: %s\n", name, rebuildErr)
			}

			return rebuildErr
		})
	}

	return grp.Wait()
}

// ShowBinaryRepository shows the repository URL for a given binary. It prints
// the repository URL to the standard output (or another defined [io.Writer]), or
// an error if the binary cannot be found. If the open flag is set, it opens the
// repository URL in the default system browser.
func (g *Gobin) ShowBinaryRepository(ctx context.Context, bin model.Binary, open bool) error {
	repoURL, err := g.binaryManager.GetBinaryRepository(ctx, bin)
	if err != nil {
		if errors.Is(err, toolchain.ErrBinaryNotFound) {
			fmt.Fprintf(g.stdErr, "❌ binary %q not found\n", bin.String())
		} else {
			fmt.Fprintf(g.stdErr, "❌ error getting repository for binary %q\n", bin.String())
		}

		return err
	}

	if open {
		return g.resource.Open(ctx, repoURL)
	}

	fmt.Fprintln(g.stdOut, repoURL)
	return nil
}

// UninstallBinaries uninstalls the given binaries by removing the binary files.
// It returns an error if the binary cannot be found or removed.
func (g *Gobin) UninstallBinaries(bins ...model.Binary) error {
	var errs []error
	for _, bin := range bins {
		err := g.binaryManager.UninstallBinary(bin)
		if errors.Is(err, os.ErrNotExist) {
			fmt.Fprintf(g.stdErr, "❌ binary %q not found\n", bin)
		} else if err != nil {
			fmt.Fprintf(g.stdErr, "❌ error uninstalling binary %q\n", bin)
		}

		errs = append(errs, err)
	}

	return errors.Join(errs...)
}

// UpgradeBinaries upgrades the given binaries or all binaries in the Go binary
// directory. If majorUpgrade is set, it upgrades the major version of the
// binaries. It returns an error if the binary directory cannot be determined or
// listed. The command runs in parallel, launching go routines to upgrade the
// binaries up to the given parallelism.
func (g *Gobin) UpgradeBinaries(
	ctx context.Context,
	majorUpgrade bool,
	parallelism int,
	bins ...model.Binary,
) error {
	binPaths, err := g.getBinaryPaths(bins)
	if err != nil {
		return err
	}

	grp := new(errgroup.Group)
	grp.SetLimit(parallelism)

	for _, bin := range binPaths {
		grp.Go(func() error {
			upErr := g.binaryManager.UpgradeBinary(ctx, bin, majorUpgrade)
			if errors.Is(upErr, toolchain.ErrBinaryNotFound) {
				fmt.Fprintf(g.stdErr, "❌ binary %q not found\n", filepath.Base(bin))
			} else if upErr != nil {
				fmt.Fprintf(g.stdErr, "❌ error upgrading binary %q: %s\n", filepath.Base(bin), upErr)
			}

			return upErr
		})
	}

	return grp.Wait()
}

// getBinaryPaths returns the paths of the given binaries in the Go binary
// directory, or of all binaries in it if none is given.
func (g *Gobin) getBinaryPaths(bins []model.Binary) ([]string, error) {
	goBinPath := g.workspace.GetGoBinPath()
	if len(bins) == 0 {
		return g.fs.ListBinaries(goBinPath)
	}

	binPaths := make([]string, 0, len(bins))
	for _, bin := range bins {
		binPaths = append(binPaths, filepath.Join(goBinPath, bin.String()))
	}

	return binPaths, nil
}

// printInstallError prints why a package was not installed, and how to solve it
// if possible. It ignores failures of the go command, which prints its own errors.
func (g *Gobin) printInstallError(pkg model.Package, err error) {
	if _, isExitErr := errors.AsType[*exec.ExitError](err); err == nil || isExitErr {
		return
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

	fmt.Fprintf(g.stdErr, "❌ error installing package %q: %s%s\n", pkg, err, remedyMsg)
}

// checkLinkConflicts checks if two packages need the same link, as far as that
// is known before the installation.
func checkLinkConflicts(packages []model.Package, kind model.Kind) error {
	links := map[string]model.Package{}

	for _, pkg := range packages {
		link, known := pkg.GetLinkName(pkg.GetBinaryName(), kind)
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

// printBinaryDiagnostics prints the binary diagnostics to the standard output
// (or another defined [io.Writer]).
func (g *Gobin) printBinaryDiagnostics(diags []model.BinaryDiagnostic) error {
	var withIssues, incomplete int
	reported := make([]model.BinaryDiagnostic, 0, len(diags))
	for _, d := range diags {
		if d.HasIssues() {
			withIssues++
		}

		if len(d.FailedChecks) > 0 {
			incomplete++
		}

		if d.HasIssues() || len(d.FailedChecks) > 0 {
			reported = append(reported, d)
		}
	}

	sort.Slice(reported, func(i, j int) bool {
		return reported[i].Name < reported[j].Name
	})

	data := struct {
		Total      int
		WithIssues int
		Incomplete int
		Diags      []model.BinaryDiagnostic
	}{
		Total:      len(diags),
		WithIssues: withIssues,
		Incomplete: incomplete,
		Diags:      reported,
	}

	tmplParsed := template.Must(template.New("doctor").Parse(doctorTemplate))
	if err := tmplParsed.Execute(g.stdOut, data); err != nil {
		slog.Default().Error("error executing template", "template", tmplParsed.Name(), "err", err)
		return err
	}

	return nil
}

// printBinaries prints the binaries to the standard output (or another defined
// [io.Writer]). If managed is false, it prints the installed binaries, highlighting
// the managed binaries in green. If managed is true, it prints the managed
// binaries, highlighting the pinned binaries in green.
func (g *Gobin) printBinaries(binInfos []model.BinaryInfo, managed bool) error {
	sort.Slice(binInfos, func(i, j int) bool {
		if binInfos[i].Binary.Name != binInfos[j].Binary.Name {
			return binInfos[i].Binary.Name < binInfos[j].Binary.Name
		}

		return binInfos[i].Module.Version.Compare(binInfos[j].Module.Version) > 0
	})

	maxNameWidth := getColumnMaxWidth(
		"Name",
		binInfos,
		func(bin model.BinaryInfo) string { return bin.Binary.Name },
	)
	maxModulePathWidth := getColumnMaxWidth(
		"Module",
		binInfos,
		func(bin model.BinaryInfo) string { return bin.Module.Path },
	)
	maxModuleVersionWidth := getColumnMaxWidth(
		"Version",
		binInfos,
		func(bin model.BinaryInfo) string { return bin.Module.Version.String() },
	)

	data := struct {
		Binaries           []model.BinaryInfo
		NameWidth          int
		ModulePathWidth    int
		ModuleVersionWidth int
	}{
		Binaries:           binInfos,
		NameWidth:          maxNameWidth,
		ModulePathWidth:    maxModulePathWidth,
		ModuleVersionWidth: maxModuleVersionWidth,
	}

	tmpl := listInstalledTemplate
	if managed {
		tmpl = listManagedTemplate
	}

	tmplParsed := template.Must(template.New("list").Funcs(template.FuncMap{
		"add":    add,
		"color":  colorize,
		"repeat": strings.Repeat,
	}).Parse(tmpl))

	if err := tmplParsed.Execute(g.stdOut, data); err != nil {
		slog.Default().Error("error executing template", "template", tmplParsed.Name(), "err", err)
		return err
	}

	return nil
}

// printOutdatedBinaries prints the outdated binaries to the standard output
// (or another defined [io.Writer]).
func (g *Gobin) printOutdatedBinaries(binInfos []model.BinaryUpgradeInfo) error {
	sort.Slice(binInfos, func(i, j int) bool {
		return binInfos[i].Binary.Name < binInfos[j].Binary.Name
	})

	maxNameWidth := getColumnMaxWidth(
		"Name",
		binInfos,
		func(bin model.BinaryUpgradeInfo) string { return bin.Binary.Name },
	)
	maxModulePathWidth := getColumnMaxWidth(
		"Module",
		binInfos,
		func(bin model.BinaryUpgradeInfo) string { return bin.Module.Path },
	)
	maxModuleVersionWidth := getColumnMaxWidth(
		"Current",
		binInfos,
		func(bin model.BinaryUpgradeInfo) string { return bin.Module.Version.String() },
	)
	maxLatestVersionWidth := getColumnMaxWidth(
		"Latest",
		binInfos,
		func(bin model.BinaryUpgradeInfo) string { return bin.LatestModule.Version.String() },
	)

	data := struct {
		Binaries           []model.BinaryUpgradeInfo
		NameWidth          int
		ModulePathWidth    int
		ModuleVersionWidth int
		LatestVersionWidth int
	}{
		Binaries:           binInfos,
		NameWidth:          maxNameWidth,
		ModulePathWidth:    maxModulePathWidth,
		ModuleVersionWidth: maxModuleVersionWidth,
		LatestVersionWidth: maxLatestVersionWidth,
	}

	tmplParsed := template.Must(template.New("outdated").Funcs(template.FuncMap{
		"add":    add,
		"color":  colorize,
		"repeat": strings.Repeat,
	}).Parse(outdatedTemplate))

	if err := tmplParsed.Execute(g.stdOut, data); err != nil {
		slog.Default().Error("error executing template", "err", err)
		return err
	}

	return nil
}

// add adds the given integers.
func add(args ...int) int {
	sum := 0
	for _, v := range args {
		sum += v
	}
	return sum
}

// colorize colorizes a given string with a given color.
func colorize(s, color string) string {
	colors := map[string]string{
		"red":   "\033[31m",
		"green": "\033[32m",
		"reset": "\033[0m",
	}
	return colors[color] + s + colors["reset"]
}

// getColumnMaxWidth gets the maximum width of a column for a given header and
// items.
func getColumnMaxWidth[T any](header string, items []T, accessor func(T) string) int {
	maxWidth := len(header)
	for _, item := range items {
		if width := len(accessor(item)); width > maxWidth {
			maxWidth = width
		}
	}
	return maxWidth
}
