package model

// BinaryDiagnostic represents the diagnostic results for a binary.
type BinaryDiagnostic struct {
	Name                  string
	Version               string
	NotInPath             bool
	DuplicatesInPath      []string
	IsNotManaged          bool
	IsPseudoVersion       bool
	NotBuiltWithGoModules bool
	IsOrphaned            bool
	// IsRebuildable is true if the binary can be downloaded and built again.
	IsRebuildable bool
	GoVersion     struct {
		Actual   string
		Expected string
	}
	Platform struct {
		Actual   string
		Expected string
	}
	Retracted       string
	Deprecated      string
	Vulnerabilities []Vulnerability
	// HasUpgrade is true if there is a newer version. It is only checked for
	// binaries with issues that an upgrade may solve.
	HasUpgrade bool
	// BrokenLink is the target of the link, if it does not exist.
	BrokenLink string
	// FailedChecks holds the errors of the checks that could not be done.
	FailedChecks []error
}

// DiagnosticReport is what the doctor command shows about a binary.
type DiagnosticReport struct {
	Name    string  `json:"name"`
	Version string  `json:"version,omitempty"`
	Issues  []Issue `json:"issues"`
	// Applied is the command that was run to fix the issues, if any. The issues are
	// the ones that remain after it.
	Applied      string   `json:"applied,omitempty"`
	FailedChecks []string `json:"failedChecks,omitempty"`
}

// Issue is a problem found in a binary. Scripts depend on the types, and on the
// names of the JSON fields.
type Issue struct {
	Type    string `json:"type"`
	Details string `json:"details"`
	Command string `json:"command,omitempty"`
	// Action is the name of the command, such as upgrade.
	Action          string          `json:"-"`
	Paths           []string        `json:"paths,omitempty"`
	Vulnerabilities []Vulnerability `json:"vulnerabilities,omitempty"`
}
