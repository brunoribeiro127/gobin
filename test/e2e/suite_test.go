package e2e_test

import (
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"golang.org/x/mod/module"
	"golang.org/x/mod/zip"
)

const (
	// toolPackage is a package with several versions, including a v2 module.
	toolPackage = "example.com/tool/cmd/tool"
	// commitVersion is the version of the last commit in the main branch of
	// example.com/tool.
	commitVersion = "v1.0.2-0.20250101000000-abcdef123456"
	// otherPackage is a package with a single version.
	otherPackage = "example.com/other"
	// clashPackage is a package from another module with the same binary name as
	// toolPackage.
	clashPackage = "example.com/clash/cmd/tool"
	// movedPackage is a package from a module that moves to example.com/after in
	// v1.1.0.
	movedPackage = "example.com/before/cmd/moved"
	// oldPackage is a package from a deprecated module. Version v1.0.0 is
	// retracted by v1.1.0.
	oldPackage = "example.com/old"
	// withdrawnPackage is a package where v1.1.1 retracts v1.1.0 and itself.
	withdrawnPackage = "example.com/withdrawn"
	// vulnerabilityID identifies the only entry in the vulnerability database. It
	// affects example.com/tool before v1.0.1.
	vulnerabilityID = "GO-2025-9999"
)

// suite holds what all tests share: the gobin binary, a local module proxy, a
// local vulnerability database and the Go caches. Nothing in it points to the user's own directories,
// except the Go build cache, which only stores build results.
type suite struct {
	gobin    string
	proxyURL string
	vulnDB   string
	modCache string
	goCache  string
}

// newSuite builds the gobin binary and publishes the test modules.
func newSuite(t *testing.T) *suite {
	t.Helper()

	gobin := filepath.Join(t.TempDir(), exe("gobin"))
	// Released binaries are built with another Go version than the installed one.
	args := []string{"build", "-ldflags", "-X runtime.buildVersion=go1.20", "-o", gobin}
	// The binary writes coverage data to this directory, if it is set.
	if os.Getenv("GOCOVERDIR") != "" {
		args = append(args, "-cover")
	}
	goCommand(t, append(args, "github.com/brunoribeiro127/gobin/cmd/gobin")...)

	proxyDir := t.TempDir()
	for _, version := range []string{"v1.0.0", "v1.0.1", "v1.1.0", "v1.2.0-rc.1"} {
		publish(t, proxyDir, "example.com/tool", version, "cmd/tool")
	}
	publish(t, proxyDir, "example.com/tool", commitVersion, "cmd/tool")
	writeFile(
		t,
		filepath.Join(proxyDir, "example.com", "tool", "@v", "main.info"),
		fmt.Sprintf("{\"Version\":%q}", commitVersion),
	)
	publish(t, proxyDir, "example.com/tool/v2", "v2.0.0", "cmd/tool")
	publish(t, proxyDir, "example.com/other", "v1.0.0", ".")
	publish(t, proxyDir, "example.com/clash", "v1.0.0", "cmd/tool")
	publish(t, proxyDir, "example.com/multi", "v1.0.0", "cmd/one", "cmd/two")
	publish(t, proxyDir, "example.com/old", "v1.0.0", ".")
	publishWithGoMod(t, proxyDir, "example.com/old", "v1.1.0", `// Deprecated: use example.com/tool instead.
module example.com/old

go 1.21

retract v1.0.0 // loses data
`, ".")

	// The latest version is v1.0.0, because v1.1.1 also retracts itself.
	publish(t, proxyDir, withdrawnPackage, "v1.0.0", ".")
	publish(t, proxyDir, withdrawnPackage, "v1.1.0", ".")
	publishWithGoMod(t, proxyDir, withdrawnPackage, "v1.1.1", "module "+withdrawnPackage+`

go 1.21

retract v1.1.0 // loses data
retract v1.1.1
`, ".")

	publish(t, proxyDir, "example.com/before", "v1.0.0", "cmd/moved")
	publishWithGoMod(t, proxyDir, "example.com/before", "v1.1.0", "module example.com/after\n\ngo 1.21\n", "cmd/moved")
	publish(t, proxyDir, "example.com/after", "v1.1.0", "cmd/moved")
	publish(t, proxyDir, "example.com/after", "v1.2.0", "cmd/moved")

	for _, version := range []string{"v2.0.0+incompatible", "v2.1.0+incompatible"} {
		publish(t, proxyDir, "example.com/legacy", version, "cmd/legacy")
	}
	publish(t, proxyDir, "example.com/legacy/v3", "v3.0.0", "cmd/legacy")
	publish(t, proxyDir, "gopkg.in/dotted.v2", "v2.0.0", "cmd/dotted")
	publish(t, proxyDir, "gopkg.in/dotted.v2", "v2.1.0", "cmd/dotted")
	publish(t, proxyDir, "gopkg.in/dotted.v3", "v3.0.0", "cmd/dotted")
	publish(t, proxyDir, "example.com/upper", "v1.0.0-RC.1", ".")
	publish(t, proxyDir, "example.com/upper", "v1.0.0-RC.2", ".")
	for _, version := range []string{"v1.0.0", "v1.1.0"} {
		publish(t, proxyDir, "example.com/tool-v2", version, ".")
		publish(t, proxyDir, "example.com/named", version, "cmd/v1")
	}

	// A real proxy is an HTTP server too, so missing modules give the same errors.
	proxy := httptest.NewServer(http.FileServer(http.Dir(proxyDir)))
	t.Cleanup(proxy.Close)

	vulnDBDir := t.TempDir()
	writeVulnDB(t, vulnDBDir)
	vulnDB := httptest.NewServer(http.FileServer(http.Dir(vulnDBDir)))
	t.Cleanup(vulnDB.Close)

	return &suite{
		gobin:    gobin,
		proxyURL: proxy.URL,
		vulnDB:   vulnDB.URL,
		modCache: t.TempDir(),
		goCache:  goCommand(t, "env", "GOCACHE"),
	}
}

// environment is an isolated home and Go binary directory to run gobin in.
type environment struct {
	suite *suite
	home  string
	goBin string
	work  string
	// path holds the directories to put first in PATH.
	path []string
	// vars holds environment variables that replace the default ones.
	vars []string
}

// newEnvironment creates an environment with empty directories.
func (s *suite) newEnvironment(t *testing.T) *environment {
	t.Helper()

	e := &environment{
		suite: s,
		home:  t.TempDir(),
		goBin: t.TempDir(),
		work:  t.TempDir(),
	}
	e.path = []string{e.goBin}

	// Telemetry is written in the background, while the home is being removed.
	res := e.exec(t, "go", "telemetry", "off")
	require.Zero(t, res.exitCode, res.stderr)

	return e
}

// withGoBin returns the same environment with another Go binary directory.
func (e *environment) withGoBin(goBin string) *environment {
	other := *e
	other.goBin = goBin
	other.path = []string{goBin}

	return &other
}

// withVars returns the same environment with other environment variables.
func (e *environment) withVars(vars ...string) *environment {
	other := *e
	other.vars = vars

	return &other
}

// result is the result of running a command.
type result struct {
	stdout   string
	stderr   string
	exitCode int
}

// run runs gobin with the given arguments and returns its result.
func (e *environment) run(t *testing.T, args ...string) result {
	t.Helper()

	return e.exec(t, e.suite.gobin, args...)
}

// mustRun runs gobin with the given arguments and fails the test if it does not
// succeed.
func (e *environment) mustRun(t *testing.T, args ...string) result {
	t.Helper()

	res := e.run(t, args...)
	require.Zero(t, res.exitCode, "gobin %s\nstdout: %s\nstderr: %s", strings.Join(args, " "), res.stdout, res.stderr)

	return res
}

// toolVersion runs the installed tool, which prints its module version.
func (e *environment) toolVersion(t *testing.T) string {
	t.Helper()

	res := e.exec(t, filepath.Join(e.goBin, exe("tool")))
	require.Zero(t, res.exitCode, res.stderr)

	return strings.TrimSpace(res.stdout)
}

// links returns the entries in the Go binary directory by name, with the name
// of the managed binary they link to. Regular files have an empty target.
func (e *environment) links(t *testing.T) map[string]string {
	t.Helper()

	links := map[string]string{}
	for _, name := range fileNames(t, e.goBin) {
		target, err := os.Readlink(filepath.Join(e.goBin, exe(name)))
		if err != nil {
			links[name] = ""
			continue
		}

		require.Equal(t, e.managedDir(), filepath.Dir(target))
		links[name] = strings.TrimSuffix(filepath.Base(target), exe(""))
	}

	return links
}

// managed returns the names of the binaries in the managed directory.
func (e *environment) managed(t *testing.T) []string {
	t.Helper()

	return fileNames(t, e.managedDir())
}

// managedDir returns the directory where gobin stores the managed binaries.
func (e *environment) managedDir() string {
	if runtime.GOOS == "windows" {
		return filepath.Join(e.home, "AppData", "Local", "gobin", "bin")
	}

	return filepath.Join(e.home, ".gobin", "bin")
}

// exec runs a command in the environment.
func (e *environment) exec(t *testing.T, name string, args ...string) result {
	t.Helper()

	var stdout, stderr bytes.Buffer
	cmd := exec.CommandContext(t.Context(), name, args...)
	cmd.Dir = e.work
	cmd.Env = e.env()
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		var exitErr *exec.ExitError
		require.ErrorAs(t, err, &exitErr)
	}

	return result{
		stdout:   stripColors(stdout.String()),
		stderr:   stripColors(stderr.String()),
		exitCode: cmd.ProcessState.ExitCode(),
	}
}

// env returns the environment variables to run commands with. It starts empty,
// so that the settings of the user running the tests have no effect.
func (e *environment) env() []string {
	path := append(slices.Clone(e.path), os.Getenv("PATH"))
	env := []string{
		"HOME=" + e.home,
		"USERPROFILE=" + e.home,
		"APPDATA=" + filepath.Join(e.home, "AppData", "Roaming"),
		"GOBIN=" + e.goBin,
		"GOPATH=" + filepath.Join(e.home, "go"),
		"GOCACHE=" + e.suite.goCache,
		"GOMODCACHE=" + e.suite.modCache,
		"GOPROXY=" + e.suite.proxyURL,
		"GOSUMDB=off",
		"GOVULNDB=" + e.suite.vulnDB,
		"GOENV=off",
		"GOTOOLCHAIN=local",
		"GOFLAGS=-modcacherw",
		"PATH=" + strings.Join(path, string(filepath.ListSeparator)),
	}

	// Windows needs these to start processes and create temporary files, except
	// GOCOVERDIR, which is for the coverage data.
	for _, key := range []string{"GOCOVERDIR", "SYSTEMROOT", "TEMP", "TMP", "PATHEXT", "COMSPEC"} {
		if value, ok := os.LookupEnv(key); ok {
			env = append(env, key+"="+value)
		}
	}

	return append(env, e.vars...)
}

// publish adds a module version to the proxy. The module has a command in each
// of the given directories, which prints the module version.
func publish(t *testing.T, proxyDir, modulePath, version string, commandDirs ...string) {
	t.Helper()

	publishWithGoMod(
		t,
		proxyDir,
		modulePath,
		version,
		fmt.Sprintf("module %s\n\ngo 1.21\n", modulePath),
		commandDirs...)
}

// publishWithGoMod is like publish, with the given go.mod content.
func publishWithGoMod(t *testing.T, proxyDir, modulePath, version, goMod string, commandDirs ...string) {
	t.Helper()

	source := fmt.Sprintf("package main\n\nimport \"fmt\"\n\nfunc main() { fmt.Println(%q) }\n", version)

	moduleDir := t.TempDir()
	// Versions v2 or higher without a go.mod file are incompatible.
	if !strings.HasSuffix(version, "+incompatible") {
		writeFile(t, filepath.Join(moduleDir, "go.mod"), goMod)
	}
	for _, dir := range commandDirs {
		writeFile(t, filepath.Join(moduleDir, dir, "main.go"), source)
	}

	var archive bytes.Buffer
	err := zip.CreateFromDir(&archive, module.Version{Path: modulePath, Version: version}, moduleDir)
	require.NoError(t, err)

	versionsDir := filepath.Join(proxyDir, filepath.FromSlash(modulePath), "@v")
	fileName, err := module.EscapeVersion(version)
	require.NoError(t, err)
	info := fmt.Sprintf("{\"Version\":%q,\"Time\":\"2025-01-01T00:00:00Z\"}", version)
	writeFile(t, filepath.Join(versionsDir, fileName+".info"), info)
	writeFile(t, filepath.Join(versionsDir, fileName+".mod"), goMod)
	writeFile(t, filepath.Join(versionsDir, fileName+".zip"), archive.String())

	listPath := filepath.Join(versionsDir, "list")
	list, err := os.ReadFile(listPath)
	if !errors.Is(err, os.ErrNotExist) {
		require.NoError(t, err)
	}
	writeFile(t, listPath, string(list)+version+"\n")
}

// writeVulnDB writes a vulnerability database with a single entry, in the
// format described in https://go.dev/doc/security/vuln/database.
func writeVulnDB(t *testing.T, dir string) {
	t.Helper()

	files := map[string]string{
		"index/db": `{"modified":"2025-01-01T00:00:00Z"}`,
		"index/modules": `[{"path":"example.com/tool","vulns":[
			{"id":"` + vulnerabilityID + `","modified":"2025-01-01T00:00:00Z","fixed":"1.0.1"}
		]}]`,
		"ID/" + vulnerabilityID: `{
			"schema_version": "1.3.1",
			"id": "` + vulnerabilityID + `",
			"modified": "2025-01-01T00:00:00Z",
			"published": "2025-01-01T00:00:00Z",
			"details": "Test vulnerability.",
			"affected": [{
				"package": {"name": "example.com/tool", "ecosystem": "Go"},
				"ranges": [{"type": "SEMVER", "events": [{"introduced": "0"}, {"fixed": "1.0.1"}]}],
				"ecosystem_specific": {"imports": [{"path": "example.com/tool/cmd/tool"}]}
			}],
			"database_specific": {"url": "https://pkg.go.dev/vuln/` + vulnerabilityID + `"}
		}`,
	}

	for name, content := range files {
		var compressed bytes.Buffer
		writer := gzip.NewWriter(&compressed)
		_, err := writer.Write([]byte(content))
		require.NoError(t, err)
		require.NoError(t, writer.Close())

		writeFile(t, filepath.Join(dir, filepath.FromSlash(name)+".json.gz"), compressed.String())
	}
}

// writeFile writes a file, creating its directory if needed.
func writeFile(t *testing.T, path, content string) {
	t.Helper()

	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
	require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
}

// goCommand runs a go command with the user's settings and returns its output.
func goCommand(t *testing.T, args ...string) string {
	t.Helper()

	output, err := exec.CommandContext(t.Context(), "go", args...).CombinedOutput()
	require.NoError(t, err, string(output))

	return strings.TrimSpace(string(output))
}

// fileNames returns the names of the files in a directory, without the
// executable extension.
func fileNames(t *testing.T, dir string) []string {
	t.Helper()

	entries, err := os.ReadDir(dir)
	require.NoError(t, err)

	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		names = append(names, strings.TrimSuffix(entry.Name(), exe("")))
	}

	return names
}

// exe returns the file name of an executable on the current system.
func exe(name string) string {
	if runtime.GOOS == "windows" {
		return name + ".exe"
	}

	return name
}

// stripColors removes the color codes from a command output.
func stripColors(s string) string {
	return regexp.MustCompile(`\x1b\[\d+m`).ReplaceAllString(s, "")
}

// installLocal builds a module from the working directory into the Go binary
// directory. The binary is named after the last element of the module path.
func installLocal(t *testing.T, e *environment, modulePath string) {
	t.Helper()

	writeFile(t, filepath.Join(e.work, "go.mod"), "module "+modulePath+"\n\ngo 1.21\n")
	writeFile(t, filepath.Join(e.work, "main.go"), "package main\n\nfunc main() {}\n")
	res := e.exec(t, "go", "install", ".")
	require.Zero(t, res.exitCode, res.stderr)
}

// modTime returns the modification time of a file.
func modTime(t *testing.T, path string) int64 {
	t.Helper()

	info, err := os.Stat(path)
	require.NoError(t, err)

	return info.ModTime().UnixNano()
}
