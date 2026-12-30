package model

// ModuleOrigin represents the origin of a module containing the version control
// system, the URL, the hash and optionally the reference.
type ModuleOrigin struct {
	VCS  string  `json:"VCS"`
	URL  string  `json:"URL"`
	Hash string  `json:"Hash"`
	Ref  *string `json:"Ref"`
}

// ModuleInfo represents what is known about a module version.
type ModuleInfo struct {
	// Retracted explains why the version was retracted. It is empty if it was not.
	Retracted string
	// Deprecated explains why the module is deprecated. It is empty if it is not.
	Deprecated string
	// Origin is where the module comes from, if known.
	Origin *ModuleOrigin
}
