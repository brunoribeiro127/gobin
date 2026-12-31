package model

import (
	"cmp"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"
)

// ExportedBinary is an entry of an exported file: what is needed to install a
// binary again.
type ExportedBinary struct {
	Package

	// Name is the name of the binary, or empty to use the default one.
	Name string `json:"name,omitempty"`
	Kind Kind   `json:"kind"`
	Tags Tags   `json:"tags,omitempty"`
}

// NewExportedBinary creates the entry that installs the given binary.
func NewExportedBinary(info BinaryInfo) ExportedBinary {
	bin := ExportedBinary{Package: NewPackageWithVersion(info.PackagePath, info.Module.Version), Tags: info.Tags}
	bin.Name, bin.Kind, _ = info.Pin()
	if bin.Name == bin.Package.BinaryName() {
		bin.Name = ""
	}

	return bin
}

// ParseExportedBinary parses a package, which can be followed by the --name, --kind
// and --tags flags of the install command.
func ParseExportedBinary(line string) (ExportedBinary, error) {
	fields := strings.Fields(line)
	if len(fields) == 0 {
		return ExportedBinary{}, errors.New("missing package")
	}

	bin := ExportedBinary{Package: NewPackage(fields[0]), Kind: KindLatest}
	flags := flag.NewFlagSet("", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	flags.Var(&bin.Kind, "kind", "")
	flags.StringVar(&bin.Name, "name", "", "")
	flags.Var(&bin.Tags, "tags", "")

	if err := flags.Parse(fields[1:]); err != nil {
		return ExportedBinary{}, err
	}
	if err := bin.Validate(); err != nil {
		return ExportedBinary{}, err
	}
	if flags.NArg() > 0 {
		return ExportedBinary{}, fmt.Errorf("unexpected %q", flags.Arg(0))
	}

	return bin, nil
}

// Validate checks the package, the name and the build tags of the binary.
func (b ExportedBinary) Validate() error {
	if strings.HasPrefix(b.Path, "-") || !b.Package.IsValid() {
		return fmt.Errorf("invalid package: %s", b.Package)
	}
	if b.Name != "" {
		if err := ValidateBinaryName(b.Name); err != nil {
			return err
		}
	}

	return b.Tags.Validate()
}

// LinkName returns the name of the link to the binary. If it is not known before
// the installation, it returns the name of the binary and false.
func (b ExportedBinary) LinkName() (string, bool) {
	name := cmp.Or(b.Name, b.Package.BinaryName())
	if link, known := b.Package.LinkName(name, b.Kind); known {
		return link, true
	}

	return name, false
}

// String returns the line that [ParseExportedBinary] parses.
func (b ExportedBinary) String() string {
	line := b.Package.String()
	if b.Name != "" {
		line += " --name " + b.Name
	}
	if b.Kind != KindLatest {
		line += " --kind " + b.Kind.String()
	}
	if len(b.Tags) > 0 {
		line += " --tags " + b.Tags.String()
	}

	return line
}
