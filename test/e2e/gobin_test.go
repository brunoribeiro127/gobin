// Package e2e_test runs the real gobin binary against a local module proxy, in
// temporary directories and without network access.
package e2e_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGobin(t *testing.T) {
	t.Parallel()

	s := newSuite(t)

	for name, test := range map[string]func(*testing.T, *environment){
		"install latest version":                            testInstallLatest,
		"install version queries":                           testInstallVersionQueries,
		"install a branch":                                  testInstallBranch,
		"install with pin kinds":                            testInstallKinds,
		"install multiple packages":                         testInstallMultiple,
		"install unknown package fails":                     testInstallUnknown,
		"install rejects versions sharing a link":           testInstallSameLink,
		"install allows versions with different links":      testInstallDifferentLinks,
		"install creates the go bin directory":              testInstallCreatesGoBin,
		"install rejects a name used by another module":     testInstallNameTaken,
		"install rejects a name used by another file":       testInstallNameTakenByFile,
		"install rejects two modules with the same name":    testInstallSameNameTogether,
		"install with a custom name":                        testInstallCustomName,
		"install with build tags":                           testInstallTags,
		"install fails if it builds several binaries":       testInstallSeveralBinaries,
		"install rejects invalid custom names":              testInstallInvalidName,
		"install rejects a name used in the same module":    testInstallNameTakenSameModule,
		"import installs what was exported":                 testExportImport,
		"import reads a file saved by windows powershell":   testImportPowerShell,
		"import installs the other tools if one fails":      testImportPartialFailure,
		"list installed and managed binaries":               testList,
		"info shows module and location":                    testInfo,
		"pin switches between versions":                     testPin,
		"pin unknown binary fails":                          testPinUnknown,
		"pin reports every failure":                         testPinPartialFailure,
		"pin keeps a binary from another module":            testPinNameTaken,
		"outdated lists new versions":                       testOutdated,
		"outdated respects pinned versions":                 testOutdatedPinned,
		"upgrade to latest minor version":                   testUpgrade,
		"upgrade to latest major version":                   testUpgradeMajor,
		"upgrade respects pinned versions":                  testUpgradePinned,
		"upgrade all binaries":                              testUpgradeAll,
		"upgrade follows a module to its new path":          testUpgradeMovedModule,
		"migrate unmanaged binary":                          testMigrate,
		"migrate rejects a name used by another module":     testMigrateNameTaken,
		"migrate accepts a binary from a similar directory": testMigrateSimilarDirectory,
		"uninstall keeps managed binary":                    testUninstall,
		"uninstall unknown binary fails":                    testUninstallUnknown,
		"uninstall reports every failure":                   testUninstallPartialFailure,
		"prune removes only unpinned binaries":              testPrune,
		"prune removes only the given version":              testPruneVersion,
		"prune keeps binaries linked from another go bin":   testPruneOtherGoBin,
		"prune ignores a removed go bin":                    testPruneRemovedGoBin,
		"prune stops when the state is unreadable":          testPruneUnreadableState,
		"prune fails when nothing matches":                  testPruneUnknown,
		"rebuild keeps the installed version":               testRebuild,
		"rebuild and upgrade keep build tags":               testKeepTags,
		"rebuild skips local builds":                        testRebuildLocalBuild,
		"doctor finds no issues":                            testDoctorHealthy,
		"doctor reports vulnerabilities":                    testDoctorVulnerable,
		"doctor reports old modules":                        testDoctorOldModule,
		"doctor reports local builds":                       testDoctorLocalBuild,
		"doctor reports binaries not in path":               testDoctorNotInPath,
		"doctor reports duplicates in path":                 testDoctorDuplicates,
		"doctor reports self-retracted modules":             testDoctorWithdrawnModule,
		"install keeps the case of versions":                testInstallVersionCase,
		"install uses the file name of go":                  testInstallVersionName,
		"upgrade incompatible versions":                     testUpgradeIncompatible,
		"upgrade gopkg.in modules":                          testUpgradeGopkgIn,
		"upgrade a name that ends in a version":             testUpgradeVersionName,
		"doctor ignores repeated path entries":              testDoctorRepeatedPath,
		"doctor skips other files":                          testDoctorOtherFiles,
		"doctor reports broken links":                       testDoctorBrokenLink,
		"doctor shows results when a check fails":           testDoctorFailedCheck,
		"go settings from go env -w are used":               testGoEnvFile,
		"go path with several entries uses the first":       testGoPathList,
		"project in the working directory is ignored":       testProjectDirectory,
		"go command warnings are ignored":                   testGoWarnings,
		"missing go command is reported":                    testMissingGo,
		"errors are printed once":                           testErrorsPrintedOnce,
		"interrupted commands exit with the signal code":    testInterrupt,
		"help creates no files":                             testHelpCreatesNothing,
		"completion never suggests files":                   testCompletion,
		"colors are only used in a terminal":                testColors,
		"man pages are generated":                           testManPages,
		"dry run changes nothing":                           testDryRun,
		"json output is valid":                              testJSON,
		"commands reject missing or invalid args":           testInvalidArgs,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			test(t, s.newEnvironment(t))
		})
	}
}

func testInstallLatest(t *testing.T, e *environment) {
	e.mustRun(t, "install", toolPackage)

	assert.Equal(t, map[string]string{"tool": "tool@v1.1.0"}, e.links(t))
	assert.Equal(t, []string{"tool@v1.1.0"}, e.managed(t))
	assert.Equal(t, "v1.1.0", e.toolVersion(t))
}

func testInstallVersionQueries(t *testing.T, e *environment) {
	for query, version := range map[string]string{
		"v1.0.0": "v1.0.0",
		"v1.0":   "v1.0.1",
		"v1":     "v1.1.0",
	} {
		e.mustRun(t, "install", toolPackage+"@"+query)

		assert.Equal(t, map[string]string{"tool": "tool@" + version}, e.links(t), query)
		assert.Equal(t, version, e.toolVersion(t), query)
	}
}

func testInstallBranch(t *testing.T, e *environment) {
	e.mustRun(t, "install", toolPackage+"@main")
	e.mustRun(t, "install", toolPackage+"@main", "--kind", "minor")
	assert.Equal(t, map[string]string{
		"tool":      "tool@" + commitVersion,
		"tool-v1.0": "tool@" + commitVersion,
	}, e.links(t))
	assert.Equal(t, commitVersion, e.toolVersion(t))

	// It moves to the next release, not to a newer commit.
	e.mustRun(t, "upgrade", exe("tool"))
	assert.Equal(t, "v1.1.0", e.toolVersion(t))
}

func testInstallKinds(t *testing.T, e *environment) {
	e.mustRun(t, "install", toolPackage+"@v1.0.0", "--kind", "minor")
	e.mustRun(t, "install", toolPackage+"@v1.1.0", "--kind", "major")
	e.mustRun(t, "install", "example.com/tool/v2/cmd/tool")

	assert.Equal(t, map[string]string{
		"tool":      "tool@v2.0.0",
		"tool-v1":   "tool@v1.1.0",
		"tool-v1.0": "tool@v1.0.0",
	}, e.links(t))
}

func testInstallMultiple(t *testing.T, e *environment) {
	e.mustRun(t, "install", toolPackage, otherPackage)

	assert.Equal(t, map[string]string{
		"tool":  "tool@v1.1.0",
		"other": "other@v1.0.0",
	}, e.links(t))
}

func testInstallTags(t *testing.T, e *environment) {
	e.withVars("GOFLAGS=-modcacherw -tags=env").
		mustRun(t, "install", toolPackage, otherPackage, "--tags", "sqlite,json")

	for _, name := range []string{"tool", "other"} {
		res := e.exec(t, "go", "version", "-m", filepath.Join(e.goBin, exe(name)))
		assert.Contains(t, res.stdout, "-tags=sqlite,json\n")
	}
}

func testInstallSeveralBinaries(t *testing.T, e *environment) {
	res := e.run(t, "install", "example.com/multi/...")

	assert.Equal(t, 1, res.exitCode)
	assert.Contains(t, res.stderr, "the package must build exactly one binary: install each one by its own path")
	assert.Empty(t, e.links(t))
	assert.Empty(t, e.managed(t))
}

func testInstallUnknown(t *testing.T, e *environment) {
	res := e.run(t, "install", "example.com/unknown")

	assert.NotZero(t, res.exitCode)
	assert.Contains(t, res.stderr, "example.com/unknown")
	assert.Empty(t, e.links(t))
	assert.Empty(t, e.managed(t))
}

func testInstallSameLink(t *testing.T, e *environment) {
	res := e.run(t, "install", toolPackage+"@v1.0.0", toolPackage+"@v1.1.0")

	assert.NotZero(t, res.exitCode)
	assert.Contains(t, res.stderr, "--kind")
	assert.Empty(t, e.links(t))

	// The versions behind these queries are only known after building them.
	res = e.run(t, "install", toolPackage+"@latest", toolPackage+"@v1.0", "--kind", "major")
	assert.NotZero(t, res.exitCode)
	assert.Contains(t, res.stderr, "--kind")
}

func testInstallDifferentLinks(t *testing.T, e *environment) {
	e.mustRun(t, "install", toolPackage+"@v1.0", toolPackage+"@v1.1", "--kind", "minor")

	assert.Equal(t, map[string]string{
		"tool-v1.0": "tool@v1.0.1",
		"tool-v1.1": "tool@v1.1.0",
	}, e.links(t))
}

func testInstallCreatesGoBin(t *testing.T, e *environment) {
	other := e.withGoBin(filepath.Join(t.TempDir(), "go", "bin"))
	assert.Equal(t, "No binaries installed\n", other.mustRun(t, "list").stdout)
	assert.Equal(t, "0 binaries checked, 0 with issues\n", other.mustRun(t, "doctor").stdout)

	other.mustRun(t, "install", toolPackage)

	assert.Equal(t, "v1.1.0", other.toolVersion(t))
}

func testInstallNameTaken(t *testing.T, e *environment) {
	e.mustRun(t, "install", toolPackage+"@v1.0.0")

	res := e.run(t, "install", clashPackage)

	assert.NotZero(t, res.exitCode)
	assert.Contains(t, res.stderr, "example.com/tool")
	assert.Contains(t, res.stderr, "gobin install "+clashPackage+"@latest --name")
	assert.Equal(t, map[string]string{"tool": "tool@v1.0.0"}, e.links(t))
	assert.Contains(t, e.mustRun(t, "info", exe("tool")).stdout, "example.com/tool@v1.0.0")

	// A new major version is another module, but not another tool.
	e.mustRun(t, "install", "example.com/tool/v2/cmd/tool")
	assert.Equal(t, map[string]string{"tool": "tool@v2.0.0"}, e.links(t))
}

func testInstallNameTakenByFile(t *testing.T, e *environment) {
	path := filepath.Join(e.goBin, exe("tool"))
	writeFile(t, path, "my script")

	res := e.run(t, "install", toolPackage)

	assert.NotZero(t, res.exitCode)
	assert.Contains(t, res.stderr, "--name")
	content, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, "my script", string(content))
}

func testInstallSameNameTogether(t *testing.T, e *environment) {
	res := e.run(t, "install", toolPackage, clashPackage)

	assert.NotZero(t, res.exitCode)
	assert.Contains(t, res.stderr, "--name")
	assert.Empty(t, e.links(t))
}

func testInstallCustomName(t *testing.T, e *environment) {
	e.mustRun(t, "install", clashPackage)
	e.mustRun(t, "install", toolPackage+"@v1.0.0", "--name", "mytool")
	e.mustRun(t, "install", toolPackage+"@v1.0.0", "--name", "mytool", "--kind", "minor")

	assert.Equal(t, map[string]string{
		"tool":        "tool@v1.0.0",
		"mytool":      "mytool@v1.0.0",
		"mytool-v1.0": "mytool@v1.0.0",
	}, e.links(t))

	e.mustRun(t, "upgrade", "--all")
	upgraded := map[string]string{
		"tool":        "tool@v1.0.0",
		"mytool":      "mytool@v1.1.0",
		"mytool-v1.0": "mytool@v1.0.1",
	}
	assert.Equal(t, upgraded, e.links(t))

	e.mustRun(t, "pin", exe("mytool@v1.0.0"))
	upgraded["mytool"] = "mytool@v1.0.0"
	assert.Equal(t, upgraded, e.links(t))
}

func testExportImport(t *testing.T, e *environment) {
	e.mustRun(t, "install", toolPackage+"@v1.0.0", otherPackage)
	e.mustRun(t, "install", toolPackage+"@v1.0.0", "--name", "mytool", "--kind", "minor", "--tags", "sqlite,json")
	installLocal(t, e, "example.com/org/script")

	exported := e.mustRun(t, "export")
	assert.Contains(t, exported.stderr, "- script  built from local source code, skipped\n")
	assert.Contains(t, exported.stdout, toolPackage+"@v1.0.0 --name mytool --kind minor --tags sqlite,json\n")

	// A new computer does not have the Go binary directory yet.
	other := e.suite.newEnvironment(t).withGoBin(filepath.Join(t.TempDir(), "go", "bin"))
	file := filepath.Join(other.work, "binaries.txt")
	writeFile(t, file, exported.stdout)
	assert.Contains(t, other.mustRun(t, "import", file).stdout, "3 installed\n")

	expected := e.links(t)
	delete(expected, "script")
	assert.Equal(t, expected, other.links(t))

	writeFile(t, file, e.mustRun(t, "export", "--json").stdout)
	assert.Equal(t, "0 installed, 3 already installed\n", other.mustRun(t, "import", file).stdout)
}

func testImportPowerShell(t *testing.T, e *environment) {
	if runtime.GOOS != "windows" {
		t.Skip("windows powershell only exists on windows")
	}

	e.mustRun(t, "install", toolPackage+"@v1.0.0")

	for _, flags := range []string{"", "--json"} {
		file := filepath.Join(e.work, "binaries.txt")
		script := "& '" + e.suite.gobin + "' export " + flags + " > '" + file + "'"
		res := e.exec(t, "powershell.exe", "-NoProfile", "-Command", script)
		require.Zero(t, res.exitCode, res.stderr)

		content, err := os.ReadFile(file)
		require.NoError(t, err)
		require.True(t, bytes.HasPrefix(content, []byte("\xff\xfe")), "%q", content)

		assert.Equal(t, "0 installed, 1 already installed\n", e.mustRun(t, "import", file).stdout)
	}
}

func testImportPartialFailure(t *testing.T, e *environment) {
	file := filepath.Join(e.work, "binaries.txt")
	writeFile(t, file, "example.com/unknown@v1.0.0\n"+toolPackage+"@v1.0.0\n")

	res := e.run(t, "import", file)
	assert.Equal(t, 1, res.exitCode)
	assert.Contains(t, res.stdout, "1 installed, 1 failed")
	assert.Contains(t, res.stderr, "example.com/unknown@v1.0.0")
	assert.Equal(t, map[string]string{"tool": "tool@v1.0.0"}, e.links(t))

	res = e.run(t, "import", filepath.Join(e.work, "missing.txt"))
	assert.Equal(t, 1, res.exitCode)
	assert.Contains(t, res.stderr, "missing.txt")

	assert.Equal(t, 1, e.run(t, "import", e.work).exitCode)
}

func testInstallInvalidName(t *testing.T, e *environment) {
	for _, name := range []string{"", "a/b", `a\b`, "..", "-a", "a@v1", "a-v1", "a b"} {
		res := e.run(t, "install", toolPackage, "--name", name)
		assert.NotZero(t, res.exitCode, name)
		assert.Contains(t, res.stderr, "invalid name", name)
	}

	res := e.run(t, "install", toolPackage, otherPackage, "--name", "mytool")
	assert.NotZero(t, res.exitCode)
	assert.Contains(t, res.stderr, "--name")
	assert.Empty(t, e.links(t))
}

func testInstallNameTakenSameModule(t *testing.T, e *environment) {
	e.mustRun(t, "install", "example.com/multi/cmd/one", "--name", "mytool")

	res := e.run(t, "install", "example.com/multi/cmd/two", "--name", "mytool")

	assert.NotZero(t, res.exitCode)
	assert.Contains(t, res.stderr, "example.com/multi/cmd/one")
	assert.Contains(t, e.mustRun(t, "info", exe("mytool")).stdout, "example.com/multi/cmd/one")
}

func testList(t *testing.T, e *environment) {
	assert.Equal(t, "No binaries installed\n", e.mustRun(t, "list").stdout)

	e.mustRun(t, "install", toolPackage+"@v1.0.0")
	e.mustRun(t, "install", toolPackage+"@v1.1.0", otherPackage)

	installed := e.mustRun(t, "list").stdout
	assert.Regexp(t, `other +v1\.0\.0 +example\.com/other`, installed)
	assert.Regexp(t, `tool +v1\.1\.0 +example\.com/tool\n`, installed)
	assert.NotContains(t, installed, "v1.0.1")
	assert.NotRegexp(t, `tool +v1\.0\.0`, installed)

	managed := e.mustRun(t, "list", "--managed").stdout
	assert.Regexp(t, `tool +v1\.0\.0 +example\.com/tool\n`, managed)
	assert.Regexp(t, `tool +v1\.1\.0 +example\.com/tool +pinned\n`, managed)
}

func testInfo(t *testing.T, e *environment) {
	e.mustRun(t, "install", toolPackage)

	info := e.mustRun(t, "info", exe("tool")).stdout
	assert.Contains(t, info, filepath.Join(e.goBin, exe("tool")))
	assert.Contains(t, info, filepath.Join(e.managedDir(), exe("tool@v1.1.0")))
	assert.Contains(t, info, "example.com/tool@v1.1.0")
	assert.Contains(t, info, toolPackage)
	assert.Regexp(t, `Pinned +latest`, info)

	e.mustRun(t, "install", toolPackage, "--kind", "major")
	assert.Regexp(t, `Pinned +v1\n`, e.mustRun(t, "info", exe("tool-v1")).stdout)
}

func testPin(t *testing.T, e *environment) {
	e.mustRun(t, "install", toolPackage+"@v1.0.0")
	e.mustRun(t, "install", toolPackage+"@v1.1.0")

	e.mustRun(t, "pin", exe("tool@v1.0"))
	assert.Equal(t, map[string]string{"tool": "tool@v1.0.0"}, e.links(t))

	e.mustRun(t, "pin", exe("tool"))
	assert.Equal(t, map[string]string{"tool": "tool@v1.1.0"}, e.links(t))

	e.mustRun(t, "pin", exe("tool@v1.0.0"), "--kind", "minor")
	assert.Equal(t, map[string]string{
		"tool":      "tool@v1.1.0",
		"tool-v1.0": "tool@v1.0.0",
	}, e.links(t))
}

func testPinUnknown(t *testing.T, e *environment) {
	res := e.run(t, "pin", exe("unknown"))

	assert.NotZero(t, res.exitCode)
	assert.Contains(t, res.stderr, "not found")
}

func testPinPartialFailure(t *testing.T, e *environment) {
	e.mustRun(t, "install", toolPackage)

	res := e.run(t, "pin", exe("unknown"), exe("tool"))

	assert.NotZero(t, res.exitCode)
	assert.Contains(t, res.stderr, "not found")
}

func testPinNameTaken(t *testing.T, e *environment) {
	e.mustRun(t, "install", toolPackage)
	e.mustRun(t, "uninstall", exe("tool"))
	res := e.exec(t, "go", "install", clashPackage+"@v1.0.0")
	require.Zero(t, res.exitCode, res.stderr)

	res = e.run(t, "pin", exe("tool"))

	assert.NotZero(t, res.exitCode)
	assert.Contains(t, res.stderr, "example.com/clash")
	assert.Equal(t, map[string]string{"tool": ""}, e.links(t))
}

func testOutdated(t *testing.T, e *environment) {
	e.mustRun(t, "install", toolPackage, otherPackage)
	assert.Contains(t, e.mustRun(t, "outdated").stdout, "All binaries are up to date")

	major := e.mustRun(t, "outdated", "--major").stdout
	assert.Regexp(t, `tool +v1\.1\.0 +v2\.0\.0`, major)
	assert.NotContains(t, major, "other")

	e.mustRun(t, "install", toolPackage+"@v1.0.0")
	assert.Regexp(t, `tool +v1\.0\.0 +v1\.1\.0`, e.mustRun(t, "outdated").stdout)
}

func testOutdatedPinned(t *testing.T, e *environment) {
	e.mustRun(t, "install", toolPackage+"@v1.0.0", "--kind", "minor")

	outdated := e.mustRun(t, "outdated", "--major").stdout
	assert.Regexp(t, `tool-v1\.0 +v1\.0\.0 +v1\.0\.1`, outdated)
}

func testUpgrade(t *testing.T, e *environment) {
	e.mustRun(t, "install", toolPackage+"@v1.0.0")
	e.mustRun(t, "upgrade", exe("tool"))

	assert.Equal(t, map[string]string{"tool": "tool@v1.1.0"}, e.links(t))
	assert.Equal(t, []string{"tool@v1.0.0", "tool@v1.1.0"}, e.managed(t))
	assert.Equal(t, "v1.1.0", e.toolVersion(t))
}

func testUpgradeMajor(t *testing.T, e *environment) {
	e.mustRun(t, "install", toolPackage+"@v1.0.0")
	e.mustRun(t, "upgrade", exe("tool"), "--major")

	assert.Equal(t, map[string]string{"tool": "tool@v2.0.0"}, e.links(t))
	assert.Equal(t, "v2.0.0", e.toolVersion(t))
}

func testUpgradePinned(t *testing.T, e *environment) {
	e.mustRun(t, "install", toolPackage+"@v1.0.0", "--kind", "minor")
	e.mustRun(t, "install", toolPackage+"@v1.0.0", "--kind", "major")
	e.mustRun(t, "upgrade", "--all", "--major")

	assert.Equal(t, map[string]string{
		"tool-v1":   "tool@v1.1.0",
		"tool-v1.0": "tool@v1.0.1",
	}, e.links(t))
}

func testUpgradeAll(t *testing.T, e *environment) {
	e.mustRun(t, "install", toolPackage+"@v1.0.0", otherPackage)
	e.mustRun(t, "upgrade", "--all")

	assert.Equal(t, map[string]string{
		"tool":  "tool@v1.1.0",
		"other": "other@v1.0.0",
	}, e.links(t))
}

func testUpgradeMovedModule(t *testing.T, e *environment) {
	e.mustRun(t, "install", movedPackage+"@v1.0.0")

	e.mustRun(t, "upgrade", exe("moved"))
	assert.Equal(t, map[string]string{"moved": "moved@v1.1.0"}, e.links(t))
	assert.Contains(t, e.mustRun(t, "info", exe("moved")).stdout, "example.com/after@v1.1.0")

	// The version from the old path is still managed.
	e.mustRun(t, "upgrade", exe("moved"))
	assert.Equal(t, map[string]string{"moved": "moved@v1.2.0"}, e.links(t))

	e.mustRun(t, "pin", exe("moved@v1.0.0"))
	assert.Equal(t, map[string]string{"moved": "moved@v1.0.0"}, e.links(t))
}

func testMigrate(t *testing.T, e *environment) {
	res := e.exec(t, "go", "install", toolPackage+"@v1.0.0")
	require.Zero(t, res.exitCode, res.stderr)
	require.Equal(t, map[string]string{"tool": ""}, e.links(t))

	assert.Contains(t, e.mustRun(t, "migrate", exe("tool")).stdout, "1 migrated")
	assert.Equal(t, map[string]string{"tool": "tool@v1.0.0"}, e.links(t))
	assert.Equal(t, "v1.0.0", e.toolVersion(t))

	again := e.run(t, "migrate", exe("tool"))
	assert.NotZero(t, again.exitCode)
	assert.Contains(t, again.stderr, "already managed")

	assert.Contains(t, e.mustRun(t, "migrate", "--all").stdout, "0 migrated, 1 already managed")
}

func testMigrateNameTaken(t *testing.T, e *environment) {
	e.mustRun(t, "install", toolPackage+"@v1.0.0")
	e.mustRun(t, "uninstall", exe("tool"))
	res := e.exec(t, "go", "install", clashPackage+"@v1.0.0")
	require.Zero(t, res.exitCode, res.stderr)

	res = e.run(t, "migrate", exe("tool"))

	assert.NotZero(t, res.exitCode)
	assert.Contains(t, res.stderr, "example.com/tool")
	assert.Equal(t, map[string]string{"tool": ""}, e.links(t))
}

func testMigrateSimilarDirectory(t *testing.T, e *environment) {
	similar := e.withGoBin(e.managedDir() + "2")
	res := similar.exec(t, "go", "install", toolPackage+"@v1.0.0")
	require.Zero(t, res.exitCode, res.stderr)

	assert.Contains(t, similar.mustRun(t, "info", exe("tool")).stdout, "not managed")
	similar.mustRun(t, "migrate", exe("tool"))
	assert.Equal(t, map[string]string{"tool": "tool@v1.0.0"}, similar.links(t))
}

func testUninstall(t *testing.T, e *environment) {
	e.mustRun(t, "install", toolPackage, otherPackage)
	e.mustRun(t, "uninstall", exe("tool"))

	assert.Equal(t, map[string]string{"other": "other@v1.0.0"}, e.links(t))
	assert.Equal(t, []string{"other@v1.0.0", "tool@v1.1.0"}, e.managed(t))
}

func testUninstallUnknown(t *testing.T, e *environment) {
	res := e.run(t, "uninstall", exe("unknown"))

	assert.NotZero(t, res.exitCode)
	assert.Contains(t, res.stderr, "not found")
}

func testUninstallPartialFailure(t *testing.T, e *environment) {
	e.mustRun(t, "install", toolPackage)

	res := e.run(t, "uninstall", exe("unknown"), exe("tool"))

	assert.NotZero(t, res.exitCode)
	assert.Contains(t, res.stderr, "not found")
	assert.Empty(t, e.links(t))
}

func testPrune(t *testing.T, e *environment) {
	e.mustRun(t, "install", toolPackage+"@v1.0.0", otherPackage)
	e.mustRun(t, "install", toolPackage+"@v1.1.0")
	e.mustRun(t, "uninstall", exe("other"))

	res := e.run(t, "prune", "--all")
	assert.NotZero(t, res.exitCode)
	assert.Contains(t, res.stderr, "--yes")
	assert.Len(t, e.managed(t), 3)

	assert.Regexp(t, `2 pruned, .* MB freed`, e.mustRun(t, "prune", "--all", "--yes").stdout)
	assert.Equal(t, "Nothing to prune\n", e.mustRun(t, "prune", "--all", "--yes").stdout)

	assert.Equal(t, []string{"tool@v1.1.0"}, e.managed(t))
	assert.Equal(t, "v1.1.0", e.toolVersion(t))
}

func testPruneVersion(t *testing.T, e *environment) {
	for _, version := range []string{"v1.0.0", "v1.0.1", "v1.1.0"} {
		e.mustRun(t, "install", toolPackage+"@"+version)
	}
	e.mustRun(t, "prune", exe("tool@v1.0.0"))

	assert.Equal(t, []string{"tool@v1.0.1", "tool@v1.1.0"}, e.managed(t))
}

func testPruneOtherGoBin(t *testing.T, e *environment) {
	other := e.withGoBin(t.TempDir())
	other.mustRun(t, "install", toolPackage+"@v1.0.0")
	e.mustRun(t, "install", toolPackage+"@v1.1.0", otherPackage)
	e.mustRun(t, "uninstall", exe("other"))

	e.mustRun(t, "prune", "--all", "--yes")

	assert.Equal(t, []string{"tool@v1.0.0", "tool@v1.1.0"}, e.managed(t))
	assert.Equal(t, "v1.0.0", other.toolVersion(t))
}

func testPruneRemovedGoBin(t *testing.T, e *environment) {
	other := e.withGoBin(t.TempDir())
	other.mustRun(t, "install", toolPackage+"@v1.0.0")
	e.mustRun(t, "install", toolPackage+"@v1.1.0")
	require.NoError(t, os.RemoveAll(other.goBin))

	e.mustRun(t, "prune", "--all", "--yes")

	assert.Equal(t, []string{"tool@v1.1.0"}, e.managed(t))
}

func testPruneUnreadableState(t *testing.T, e *environment) {
	e.mustRun(t, "install", toolPackage+"@v1.0.0")
	e.mustRun(t, "install", toolPackage+"@v1.1.0")
	statePath := filepath.Join(filepath.Dir(e.managedDir()), "state.json")
	writeFile(t, statePath, "not json")

	res := e.run(t, "prune", "--all", "--yes")

	assert.NotZero(t, res.exitCode)
	assert.Contains(t, res.stderr, statePath)
	assert.Equal(t, []string{"tool@v1.0.0", "tool@v1.1.0"}, e.managed(t))
}

func testPruneUnknown(t *testing.T, e *environment) {
	e.mustRun(t, "install", toolPackage)

	res := e.run(t, "prune", exe("unknown"), exe("tool"))

	assert.NotZero(t, res.exitCode)
	assert.Contains(t, res.stderr, "unknown")
	assert.Contains(t, res.stderr, "not found")
}

func testRebuild(t *testing.T, e *environment) {
	e.mustRun(t, "install", toolPackage+"@v1.0.0", "--kind", "minor")
	e.mustRun(t, "install", toolPackage+"@v1.2.0-rc.1")
	links := e.links(t)
	oldPath := filepath.Join(e.managedDir(), exe("tool@v1.0.0"))
	newPath := filepath.Join(e.managedDir(), exe("tool@v1.2.0-rc.1"))
	oldTime, newTime := modTime(t, oldPath), modTime(t, newPath)

	e.mustRun(t, "rebuild", exe("tool-v1.0"))
	assert.NotEqual(t, oldTime, modTime(t, oldPath))
	assert.Equal(t, newTime, modTime(t, newPath))

	e.mustRun(t, "rebuild", "--all")
	assert.NotEqual(t, newTime, modTime(t, newPath))
	assert.Equal(t, links, e.links(t))
}

func testKeepTags(t *testing.T, e *environment) {
	e.mustRun(t, "install", toolPackage+"@v1.0.0", "--tags", "sqlite,json")

	for _, command := range []string{"rebuild", "upgrade"} {
		e.mustRun(t, command, exe("tool"))

		res := e.exec(t, "go", "version", "-m", filepath.Join(e.goBin, exe("tool")))
		assert.Contains(t, res.stdout, "-tags=sqlite,json\n", command)
	}
}

func testRebuildLocalBuild(t *testing.T, e *environment) {
	installLocal(t, e, "example.com/local")

	res := e.mustRun(t, "rebuild", "--all")

	assert.Contains(t, res.stdout, "built from local source code, skipped")
	assert.Equal(t, map[string]string{"local": ""}, e.links(t))
}

func testDoctorHealthy(t *testing.T, e *environment) {
	e.mustRun(t, "install", toolPackage, otherPackage)

	assert.Equal(t, "2 binaries checked, 0 with issues\n", e.mustRun(t, "doctor").stdout)
}

func testDoctorVulnerable(t *testing.T, e *environment) {
	e.mustRun(t, "install", toolPackage+"@v1.0.0", otherPackage)

	report := e.mustRun(t, "doctor").stdout
	assert.Regexp(t, `vulnerable +1 known vulnerability +gobin upgrade tool`, report)
	assert.Contains(t, report, vulnerabilityID)
	assert.NotContains(t, report, "https://")
	assert.Contains(t, report, "2 binaries checked, 1 with issues")

	link := vulnerabilityID + "  https://pkg.go.dev/vuln/" + vulnerabilityID
	assert.Contains(t, e.mustRun(t, "doctor", "--verbose").stdout, link)

	assert.Equal(t,
		"✓ "+exe("tool")+"  v1.0.0 → v1.1.0\n1 changed\n\n2 binaries checked, 0 with issues\n",
		e.mustRun(t, "doctor", "--fix").stdout,
	)
	assert.Equal(t, "v1.1.0", e.toolVersion(t))
}

func testDoctorOldModule(t *testing.T, e *environment) {
	e.mustRun(t, "install", oldPackage+"@v1.0.0")

	report := e.mustRun(t, "doctor").stdout
	assert.Regexp(t, `retracted +loses data +gobin upgrade `, report)
	assert.Regexp(t, `deprecated +use example\.com/tool instead\.`, report)

	e.mustRun(t, "install", oldPackage+"@v1.1.0")
	assert.NotContains(t, e.mustRun(t, "doctor").stdout, "retracted")
}

func testDoctorLocalBuild(t *testing.T, e *environment) {
	installLocal(t, e, "example.com/local")

	report := e.mustRun(t, "doctor").stdout
	assert.Regexp(t, `local build +likely built from local source code`, report)
	assert.Regexp(t, `not managed .* gobin migrate local`, report)

	report = e.mustRun(t, "doctor", "--fix", "--json").stdout
	assert.Contains(t, report, `"applied": "gobin migrate `+exe("local")+`"`)
	assert.Contains(t, report, "local-build")
	assert.NotContains(t, report, "not-managed")
}

func testDoctorNotInPath(t *testing.T, e *environment) {
	e.path = nil
	e.mustRun(t, "install", toolPackage)

	assert.Contains(t, e.mustRun(t, "doctor").stdout, e.goBin+" is not in PATH\n\n1 binaries checked, 0 with issues")
}

func testDoctorDuplicates(t *testing.T, e *environment) {
	e.mustRun(t, "install", toolPackage)

	otherDir := t.TempDir()
	e.path = append(e.path, otherDir)
	binary, err := os.ReadFile(filepath.Join(e.goBin, exe("tool")))
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(otherDir, exe("tool")), binary, 0o700))

	report := e.mustRun(t, "doctor").stdout
	assert.Contains(t, report, "duplicated")
	assert.Contains(t, report, filepath.Join(e.goBin, exe("tool")))
	assert.Contains(t, report, filepath.Join(otherDir, exe("tool")))
}

func testInvalidArgs(t *testing.T, e *environment) {
	for _, args := range [][]string{
		{"install"},
		{"install", toolPackage + "@"},
		{"install", "v1"},
		{"install", toolPackage, "--rebuild"},
		{"pin"},
		{"upgrade"},
		{"upgrade", "tool", "--all"},
		{"upgrade", "--all", "--rebuild"},
		{"rebuild"},
		{"rebuild", "tool", "--all"},
		{"prune"},
		{"prune", "tool", "--all"},
		{"migrate"},
		{"uninstall"},
		{"uninstall", "tool@"},
		{"list", "--unknown"},
		{"list", "--parallelism", "0"},
	} {
		res := e.run(t, args...)
		assert.NotZero(t, res.exitCode, args)
		assert.Equal(t, 1, strings.Count(res.stderr, "✗"), "%s: %s", args, res.stderr)
	}
}

func testInstallVersionCase(t *testing.T, e *environment) {
	e.mustRun(t, "install", "example.com/upper@v1.0.0-RC.1")
	assert.Equal(t, map[string]string{"upper": "upper@v1.0.0-RC.1"}, e.links(t))
	assert.Contains(t, e.mustRun(t, "doctor").stdout, "1 binaries checked, 0 with issues")

	e.mustRun(t, "upgrade", "upper")
	e.mustRun(t, "prune", "upper@v1.0.0-RC.1")
	assert.Equal(t, []string{"upper@v1.0.0-RC.2"}, e.managed(t))
}

func testInstallVersionName(t *testing.T, e *environment) {
	e.mustRun(t, "install", "example.com/named/cmd/v1@v1.0.0")
	assert.Equal(t, map[string]string{"v1": "v1@v1.0.0"}, e.links(t))

	e.mustRun(t, "upgrade", "v1")
	assert.Equal(t, map[string]string{"v1": "v1@v1.1.0"}, e.links(t))
}

func testUpgradeIncompatible(t *testing.T, e *environment) {
	e.mustRun(t, "install", "example.com/legacy/cmd/legacy@v2.0.0+incompatible")

	e.mustRun(t, "upgrade", "legacy")
	assert.Equal(t, map[string]string{"legacy": "legacy@v2.1.0+incompatible"}, e.links(t))

	e.mustRun(t, "upgrade", "legacy", "--major")
	assert.Equal(t, map[string]string{"legacy": "legacy@v3.0.0"}, e.links(t))
}

func testUpgradeGopkgIn(t *testing.T, e *environment) {
	e.mustRun(t, "install", "gopkg.in/dotted.v2/cmd/dotted@v2.0.0")

	e.mustRun(t, "upgrade", "dotted")
	assert.Equal(t, map[string]string{"dotted": "dotted@v2.1.0"}, e.links(t))

	e.mustRun(t, "upgrade", "dotted", "--major")
	assert.Equal(t, map[string]string{"dotted": "dotted@v3.0.0"}, e.links(t))

	e.mustRun(t, "install", "gopkg.in/dotted.v2/cmd/dotted")
	assert.Equal(t, map[string]string{"dotted": "dotted@v2.1.0"}, e.links(t))
}

func testUpgradeVersionName(t *testing.T, e *environment) {
	e.mustRun(t, "install", "example.com/tool-v2@v1.0.0")
	e.mustRun(t, "install", "example.com/tool-v2@v1.0.0", "--kind", "major")

	e.mustRun(t, "upgrade", "--all")
	assert.Equal(t, map[string]string{"tool-v2": "tool-v2@v1.1.0", "tool-v2-v1": "tool-v2@v1.1.0"}, e.links(t))
}

func testDoctorRepeatedPath(t *testing.T, e *environment) {
	e.mustRun(t, "install", toolPackage)

	link := filepath.Join(t.TempDir(), "link")
	require.NoError(t, os.Symlink(e.goBin, link))
	e.path = append(e.path, e.goBin, e.goBin+string(filepath.Separator), link)

	assert.Equal(t, "1 binaries checked, 0 with issues\n", e.mustRun(t, "doctor").stdout)
}

func testDoctorOtherFiles(t *testing.T, e *environment) {
	e.mustRun(t, "install", toolPackage)
	require.NoError(t, os.WriteFile(filepath.Join(e.goBin, "script"), []byte("#!/bin/sh\n"), 0o700))

	res := e.mustRun(t, "doctor")
	assert.Equal(t, "1 binaries checked, 0 with issues\n", res.stdout)
	assert.Empty(t, res.stderr)
}

func testDoctorBrokenLink(t *testing.T, e *environment) {
	e.mustRun(t, "install", toolPackage, otherPackage)
	target := filepath.Join(e.managedDir(), exe("tool@v1.1.0"))
	require.NoError(t, os.Remove(target))

	report := e.mustRun(t, "doctor").stdout
	assert.Contains(t, report, target+" does not exist")
	assert.Contains(t, report, "2 binaries checked, 1 with issues")

	report = e.mustRun(t, "doctor", "--fix").stdout
	assert.Contains(t, report, "broken link removed\n1 changed\n\n2 binaries checked, 0 with issues\n")
	assert.NotContains(t, e.links(t), "tool")
}

func testDoctorFailedCheck(t *testing.T, e *environment) {
	installLocal(t, e, "example.com/local")
	e.mustRun(t, "install", toolPackage+"@v1.0.0")

	res := e.withVars("GOVULNDB=http://127.0.0.1:1").run(t, "doctor")
	assert.NotZero(t, res.exitCode)
	assert.Contains(t, res.stdout, "not managed")
	assert.Contains(t, res.stdout, "could not check vulnerabilities: ")
	assert.Contains(t, res.stdout, "2 binaries checked, 1 with issues, 2 not fully checked")

	res = e.withVars("GOPROXY=off", "GOMODCACHE="+t.TempDir()).run(t, "doctor")
	assert.NotZero(t, res.exitCode)
	assert.Contains(t, res.stdout, "could not check retractions and deprecations: ")
	assert.Contains(t, res.stdout, vulnerabilityID)
}

func testDoctorWithdrawnModule(t *testing.T, e *environment) {
	e.mustRun(t, "install", withdrawnPackage+"@v1.1.0")
	assert.Regexp(t, `retracted +loses data`, e.mustRun(t, "doctor").stdout)

	// Only the installed versions are downloaded.
	downloads := filepath.Join(e.suite.modCache, "cache", "download", filepath.FromSlash(withdrawnPackage), "@v")
	assert.NoFileExists(t, filepath.Join(downloads, "v1.0.0.zip"))

	e.mustRun(t, "install", withdrawnPackage+"@v1.1.1")
	assert.Contains(t, e.mustRun(t, "doctor").stdout, "retracted")
}

func testGoEnvFile(t *testing.T, e *environment) {
	configured := e.withVars("GOBIN=", "GOENV="+filepath.Join(e.home, "goenv"))
	res := configured.exec(t, "go", "env", "-w", "GOBIN="+e.goBin)
	require.Zero(t, res.exitCode, res.stderr)

	configured.mustRun(t, "install", toolPackage)

	assert.Equal(t, map[string]string{"tool": "tool@v1.1.0"}, e.links(t))
	assert.Empty(t, fileNames(t, e.work))
}

func testGoPathList(t *testing.T, e *environment) {
	first := t.TempDir()
	goPath := first + string(filepath.ListSeparator) + t.TempDir()

	e.withVars("GOBIN=", "GOPATH="+goPath).mustRun(t, "install", toolPackage)

	assert.Equal(t, []string{"tool"}, fileNames(t, filepath.Join(first, "bin")))
}

func testProjectDirectory(t *testing.T, e *environment) {
	e.mustRun(t, "install", toolPackage+"@v1.0.0")

	for name, files := range map[string]map[string]string{
		"broken module": {"go.mod": "invalid"},
		"vendor":        {"go.mod": "module example.com/project\n\ngo 1.21\n", "vendor/modules.txt": ""},
		"toolchain":     {"go.mod": "module example.com/project\n\ngo 1.99\n"},
	} {
		project := *e
		project.work = t.TempDir()
		for path, content := range files {
			writeFile(t, filepath.Join(project.work, path), content)
		}

		assert.Contains(t, project.mustRun(t, "outdated").stdout, "v1.1.0", name)
		assert.Contains(t, project.mustRun(t, "doctor").stdout, vulnerabilityID, name)
	}
}

func testGoWarnings(t *testing.T, e *environment) {
	e.mustRun(t, "install", toolPackage+"@v1.0.0")

	// With -x, go writes the commands it runs to the standard error.
	verbose := e.withVars("GOFLAGS=-modcacherw -x")

	assert.Contains(t, verbose.mustRun(t, "outdated").stdout, "v1.1.0")
	assert.Contains(t, verbose.mustRun(t, "doctor").stdout, vulnerabilityID)
}

func testMissingGo(t *testing.T, e *environment) {
	e.mustRun(t, "install", toolPackage+"@v1.0.0")
	withoutGo := e.withVars("PATH=" + e.goBin)

	for _, args := range [][]string{{"version"}, {"help"}, {"list", "--help"}, {"completion", "zsh"}} {
		withoutGo.mustRun(t, args...)
	}

	for _, args := range [][]string{{"install", toolPackage}, {"list"}, {"prune", "--all"}, {"uninstall", "tool"}} {
		res := withoutGo.run(t, args...)
		assert.NotZero(t, res.exitCode, args)
		assert.Contains(t, res.stderr, "go command not found", args)
	}

	assert.Equal(t, map[string]string{"tool": "tool@v1.0.0"}, e.links(t))
}

func testErrorsPrintedOnce(t *testing.T, e *environment) {
	e.mustRun(t, "install", toolPackage+"@v1.0.0")

	for _, tc := range []struct {
		vars     []string
		args     []string
		expected string
	}{
		{nil, []string{"list", "--unknown"}, "unknown flag: --unknown"},
		{nil, []string{"unknown"}, `unknown command "unknown"`},
		{nil, []string{"info"}, "accepts 1 arg(s), received 0"},
		{nil, []string{"info", "unknown"}, `binary "` + exe("unknown") + `" not found`},
		{nil, []string{"install", "example.com/unknown"}, "example.com/unknown"},
		{[]string{"GOPROXY=off"}, []string{"outdated"}, "module lookup disabled"},
		{[]string{"GOPROXY=off"}, []string{"repo", "tool"}, "module lookup disabled"},
		{[]string{"GOPROXY=off"}, []string{"upgrade", "tool"}, "module lookup disabled"},
	} {
		vars := append([]string{"GOMODCACHE=" + t.TempDir()}, tc.vars...)
		res := e.withVars(vars...).run(t, tc.args...)

		assert.Equal(t, 1, res.exitCode, tc.args)
		assert.Contains(t, res.stderr, tc.expected, tc.args)
		assert.Equal(t, 1, strings.Count(res.stderr, "✗"), "%s: %s", tc.args, res.stderr)
		assert.NotContains(t, res.stderr, "level=ERROR", tc.args)
	}
}

func testInterrupt(t *testing.T, e *environment) {
	if runtime.GOOS == "windows" {
		t.Skip("signals cannot be sent on windows")
	}

	requested := make(chan struct{}, 1)
	proxy := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		select {
		case requested <- struct{}{}:
		default:
		}
		<-r.Context().Done()
	}))
	defer proxy.Close()

	var stderr bytes.Buffer
	cmd := exec.CommandContext(t.Context(), e.suite.gobin, "install", toolPackage)
	cmd.Dir = e.work
	cmd.Env = e.withVars("GOPROXY="+proxy.URL, "GOMODCACHE="+t.TempDir()).env()
	cmd.Stderr = &stderr
	require.NoError(t, cmd.Start())

	<-requested
	require.NoError(t, cmd.Process.Signal(os.Interrupt))

	require.Error(t, cmd.Wait())
	assert.Equal(t, 130, cmd.ProcessState.ExitCode())
	assert.NotContains(t, stderr.String(), "✗")
}

func testHelpCreatesNothing(t *testing.T, e *environment) {
	for _, args := range [][]string{{"--help"}, {"help", "install"}, {"completion", "zsh"}, {"version"}, {"__complete", "pin", ""}} {
		e.mustRun(t, args...)
	}

	assert.NoDirExists(t, filepath.Dir(e.managedDir()))
}

func testCompletion(t *testing.T, e *environment) {
	e.mustRun(t, "install", toolPackage)

	assert.Equal(t, exe("tool")+"\n:4\n", e.mustRun(t, "__complete", "info", "to").stdout)
	assert.Equal(t, exe("tool@v1.1.0")+"\n:4\n", e.mustRun(t, "__complete", "pin", "to").stdout)

	assert.Equal(t, ":0\n", e.mustRun(t, "__complete", "import", "").stdout)
	assert.Equal(t, ":4\n", e.mustRun(t, "__complete", "import", "binaries.txt", "").stdout)

	for _, command := range []string{"install", "doctor", "list", "outdated", "version"} {
		assert.Equal(t, ":4\n", e.mustRun(t, "__complete", command, "").stdout, command)
	}
}

func testColors(t *testing.T, e *environment) {
	e.mustRun(t, "install", toolPackage)

	cmd := exec.CommandContext(t.Context(), e.suite.gobin, "list")
	cmd.Env = e.env()
	output, err := cmd.Output()
	require.NoError(t, err)
	assert.NotContains(t, string(output), "\x1b")
}

func testManPages(t *testing.T, e *environment) {
	dir := filepath.Join(e.work, "man")
	e.mustRun(t, "man", dir)

	assert.Subset(t, fileNames(t, dir), []string{"gobin.1", "gobin-install.1", "gobin-doctor.1"})

	page, err := os.ReadFile(filepath.Join(dir, "gobin-install.1"))
	require.NoError(t, err)
	assert.Contains(t, string(page), "--kind")
	assert.Contains(t, string(page), ".SH EXAMPLE")
}

func testDryRun(t *testing.T, e *environment) {
	e.mustRun(t, "install", toolPackage+"@v1.0.0")
	e.mustRun(t, "install", toolPackage+"@v1.0.1", otherPackage)
	res := e.exec(t, "go", "install", oldPackage+"@v1.1.0")
	require.Zero(t, res.exitCode, res.stderr)
	links, managed := e.links(t), e.managed(t)

	migrate := e.mustRun(t, "migrate", "--all", "--dry-run").stdout
	assert.Regexp(t, `old\S* +v1\.1\.0\n(.*\n)*1 to migrate, 2 already managed`, migrate)
	upgrade := e.mustRun(t, "upgrade", "--all", "-n").stdout
	assert.Regexp(t, `tool\S* +v1\.0\.1 → v1\.1\.0\n1 to upgrade, 2 already up to date`, upgrade)
	assert.Regexp(t, `tool +v1\.0\.0 .*\n1 to prune`, e.mustRun(t, "prune", "--all", "--dry-run").stdout)

	assert.Equal(t, links, e.links(t))
	assert.Equal(t, managed, e.managed(t))
}

func testJSON(t *testing.T, e *environment) {
	e.mustRun(t, "install", toolPackage+"@v1.0.0")

	for _, tc := range []struct {
		args     []string
		expected string
	}{
		{[]string{"list"}, `"pinnedVersion": "latest"`},
		{[]string{"info", exe("tool")}, `"size"`},
		{[]string{"outdated"}, `"latestModule": {`},
		{[]string{"export"}, `"package": "` + toolPackage + `"`},
		{[]string{"doctor"}, `"id": "` + vulnerabilityID + `"`},
	} {
		output := e.mustRun(t, append(tc.args, "--json")...).stdout
		assert.True(t, json.Valid([]byte(output)), "%s: %s", tc.args, output)
		assert.Contains(t, output, tc.expected, tc.args)
	}
}
