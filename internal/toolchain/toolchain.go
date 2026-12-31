// Package toolchain gets information and installs packages with the go command
// and govulncheck.
package toolchain

import (
	"context"
	"debug/buildinfo"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"

	"golang.org/x/mod/modfile"

	"github.com/brunoribeiro127/gobin/internal/model"
	"github.com/brunoribeiro127/gobin/internal/system"
)

var (
	// ErrBinaryBuiltWithoutGoModules indicates the binary was built without
	// module support.
	ErrBinaryBuiltWithoutGoModules = errors.New("binary built without go modules")

	// ErrNotGoBinary indicates the file is not a Go binary.
	ErrNotGoBinary = errors.New("not a Go binary")

	// ErrBinaryNotFound indicates the binary was not found.
	ErrBinaryNotFound = errors.New("binary not found")

	// ErrGoModFileNotAvailable indicates the go mod file is not available.
	ErrGoModFileNotAvailable = errors.New("go mod file not available")

	// ErrModuleNotFound indicates the module was not found.
	ErrModuleNotFound = errors.New("module not found")

	// ErrModuleInfoNotAvailable indicates the module info is not available.
	ErrModuleInfoNotAvailable = errors.New("module info not available")
)

// Toolchain is an interface for a toolchain.
type Toolchain interface {
	// BuildInfo returns the build info for a binary.
	BuildInfo(
		path string,
	) (*buildinfo.BuildInfo, error)
	// LatestModuleVersion returns the latest module version for a given module.
	LatestModuleVersion(
		ctx context.Context,
		module model.Module,
	) (model.Module, error)
	// ModuleInfo returns the information about a given module and version.
	ModuleInfo(
		ctx context.Context,
		module model.Module,
	) (model.ModuleInfo, error)
	// Install installs a package in the target path.
	Install(
		ctx context.Context,
		path string,
		pkg model.Package,
		tags model.Tags,
		rebuild bool,
		onProgress func(status string),
	) error
	// VulnCheck checks for vulnerabilities in a binary.
	VulnCheck(
		ctx context.Context,
		path string,
	) ([]model.Vulnerability, error)
}

// GoToolchain is a toolchain to interact with the Go toolchain.
type GoToolchain struct {
	buildInfo system.BuildInfo
	exec      system.Exec
	scanExec  ScanExecOutputFunc
}

// NewGoToolchain creates a new GoToolchain to interact with the Go toolchain.
func NewGoToolchain(
	buildInfo system.BuildInfo,
	exec system.Exec,
	scanExec ScanExecOutputFunc,
) *GoToolchain {
	return &GoToolchain{
		buildInfo: buildInfo,
		exec:      exec,
		scanExec:  scanExec,
	}
}

// BuildInfo returns the build info for a binary. It fails if the binary does
// not exist or was not built with Go modules.
func (t *GoToolchain) BuildInfo(path string) (*buildinfo.BuildInfo, error) {
	logger := slog.Default().With("path", path)
	logger.Info("getting build info")

	info, err := t.buildInfo.Read(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, ErrBinaryNotFound
		}

		// Only errors from the file system are about something else.
		if _, ok := errors.AsType[*os.PathError](err); !ok {
			logger.Warn("not a Go binary", "err", err)
			return nil, ErrNotGoBinary
		}

		return nil, err
	}

	if info.Main.Path == "" {
		return nil, ErrBinaryBuiltWithoutGoModules
	}

	return info, nil
}

// LatestModuleVersion returns the latest module path and version of a module
// based on the module path and version received, which can be latest or a
// specific major or minor version. It uses the go list command with the option
// -m -json to get a json response with the path to the go.mod file and the
// version. It fails if the module is not found, the go list command fails or
// the go.mod file does not contain the module information.
func (t *GoToolchain) LatestModuleVersion(
	ctx context.Context,
	module model.Module,
) (model.Module, error) {
	slog.Default().InfoContext(ctx, "getting latest module version", "module", module.Path)

	output, err := t.listModule(ctx, module)
	if err != nil {
		return model.Module{}, err
	}

	var res struct {
		GoMod   *string `json:"GoMod"`
		Version string  `json:"Version"`
	}

	if err = json.Unmarshal(output, &res); err != nil {
		return model.Module{}, fmt.Errorf("parsing latest module version: %w", err)
	}

	if res.GoMod == nil {
		return model.Module{}, ErrGoModFileNotAvailable
	}

	bytes, err := os.ReadFile(*res.GoMod)
	if err != nil {
		return model.Module{}, err
	}

	modFile, err := modfile.Parse("go.mod", bytes, nil)
	if err != nil {
		return model.Module{}, err
	}

	if modFile.Module == nil {
		return model.Module{}, ErrModuleInfoNotAvailable
	}

	return model.NewModule(modFile.Module.Mod.Path, model.NewVersion(res.Version)), nil
}

// ModuleInfo returns the retraction, deprecation and origin of a module
// version. It uses the go list command, which does not download the module. It
// fails if the module is not found or the go list command fails.
func (t *GoToolchain) ModuleInfo(
	ctx context.Context,
	module model.Module,
) (model.ModuleInfo, error) {
	slog.Default().InfoContext(ctx, "getting module info", "module", module.String())

	output, err := t.listModule(ctx, module, "-u", "-retracted")
	if err != nil {
		return model.ModuleInfo{}, err
	}

	var res struct {
		Retracted  []string            `json:"Retracted"`
		Deprecated string              `json:"Deprecated"`
		Origin     *model.ModuleOrigin `json:"Origin"`
	}

	if err = json.Unmarshal(output, &res); err != nil {
		return model.ModuleInfo{}, fmt.Errorf("parsing module info: %w", err)
	}

	return model.ModuleInfo{
		Retracted:  strings.Join(res.Retracted, "; "),
		Deprecated: res.Deprecated,
		Origin:     res.Origin,
	}, nil
}

// Install installs a package and its dependencies for the specified version in
// the target path. It uses the go install command to install the package and
// its dependencies. The build tags replace the ones in GOFLAGS, unless they are
// empty. If the rebuild flag is true, it uses the -a option to force the rebuild of
// the package and its dependencies. It calls onProgress with each download and
// compiled package. If the go install command fails, the error includes the rest of
// its output.
func (t *GoToolchain) Install(
	ctx context.Context,
	path string,
	pkg model.Package,
	tags model.Tags,
	rebuild bool,
	onProgress func(status string),
) error {
	logger := slog.Default().With("path", path, "package", pkg.String())
	logger.InfoContext(ctx, "installing package")

	// With -v, it prints each package that it compiles.
	args := []string{"install", "-v"}
	if rebuild {
		args = append(args, "-a")
	}
	if len(tags) > 0 {
		args = append(args, "-tags="+tags.String())
	}
	args = append(args, pkg.String())

	cmd := t.exec.Run(ctx, "go", args...)
	cmd.InjectEnv("GOBIN=" + path)

	var compiled int
	var details []string

	onProgress("preparing")
	err := cmd.Run(func(line string) {
		logger.InfoContext(ctx, "go install output", "line", line)

		if module, ok := strings.CutPrefix(line, "go: downloading "); ok {
			onProgress("downloading " + module)
		} else if line != "" && !strings.ContainsAny(line, " \t") {
			compiled++
			onProgress(fmt.Sprintf("compiling (%d packages)", compiled))
		} else {
			details = append(details, line)
		}
	})
	if err != nil {
		if len(details) > 0 {
			err = fmt.Errorf("%w\n%s", err, strings.Join(details, "\n"))
		}

		return err
	}

	return nil
}

// VulnCheck runs the govulncheck command to check for vulnerabilities in the
// target binary. It returns a list of vulnerabilities found in the binary. It
// uses the OpenVEX format and filters for affected vulnerabilities. It fails if
// the govulncheck command fails.
func (t *GoToolchain) VulnCheck(
	ctx context.Context,
	path string,
) ([]model.Vulnerability, error) {
	slog.Default().InfoContext(ctx, "running govulncheck", "path", path)

	cmd := t.scanExec(ctx, "-mode", "binary", "-format", "openvex", path)

	output, err := cmd.Output()
	if err != nil {
		return nil, err
	}

	var res struct {
		Statements []struct {
			Vulnerability struct {
				ID   string `json:"@id"`
				Name string `json:"name"`
			} `json:"vulnerability"`
			Products []struct {
				Modules []struct {
					ID string `json:"@id"`
				} `json:"subcomponents"`
			} `json:"products"`
			Status string `json:"status"`
		} `json:"statements"`
	}

	if err = json.Unmarshal(output, &res); err != nil {
		return nil, fmt.Errorf("parsing govulncheck response: %w", err)
	}

	var vulns = make([]model.Vulnerability, 0, len(res.Statements))
	for _, stmt := range res.Statements {
		if stmt.Status != "affected" {
			continue
		}

		vuln := model.Vulnerability{ID: stmt.Vulnerability.Name, URL: stmt.Vulnerability.ID}
		for _, product := range stmt.Products {
			for _, mod := range product.Modules {
				if strings.HasPrefix(mod.ID, "pkg:golang/stdlib@") {
					vuln.InStdlib = true
				}
			}
		}
		vulns = append(vulns, vuln)
	}

	return vulns, nil
}

// listModule runs the go list command for a module, with the given flags, and
// returns its JSON response.
func (t *GoToolchain) listModule(ctx context.Context, module model.Module, flags ...string) ([]byte, error) {
	args := append([]string{"list", "-m", "-json"}, flags...)

	output, err := t.exec.Output(ctx, "go", append(args, module.String())...).Output()
	if err == nil {
		return output, nil
	}

	if isModuleNotFound(err.Error()) {
		slog.Default().WarnContext(ctx, "module not found", "module", module.String(), "err", err)
		return nil, ErrModuleNotFound
	}

	return nil, err
}

// isModuleNotFound checks if the output contains a message indicating that a
// module was not found by a go command.
func isModuleNotFound(output string) bool {
	output = strings.ToLower(output)
	return strings.Contains(output, "no matching versions for query") ||
		strings.Contains(output, "not found") ||
		strings.Contains(output, "unknown revision")
}
