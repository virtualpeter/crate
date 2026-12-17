package pkg

import (
	"encoding/xml"
	"fmt"
	"os"
)

// PackageInfo represents the PackageInfo XML structure
type PackageInfo struct {
	XMLName           xml.Name     `xml:"pkg-info"`
	XMLNs             string       `xml:"xmlns,attr,omitempty"`
	Overwrite         string       `xml:"overwrite-permissions,attr"`
	Relocatable       string       `xml:"relocatable,attr"`
	FormatVersion     string       `xml:"format-version,attr"`
	Identifier        string       `xml:"identifier,attr"`
	Version           string       `xml:"version,attr"`
	InstallLocation   string       `xml:"install-location,attr"`
	Auth              string       `xml:"auth,attr"`
	FollowSymLinks    string       `xml:"followSymLinks,attr,omitempty"`
	PostInstallAction string       `xml:"postinstall-action,attr,omitempty"`
	VolumeCheck       *VolumeCheck `xml:"volume-check,omitempty"`
	Payload           PayloadInfo  `xml:"payload"`
}

// VolumeCheck represents volume check configuration
type VolumeCheck struct {
	MustClose []string `xml:"must-close,omitempty"`
}

// PayloadInfo represents payload metadata
type PayloadInfo struct {
	NumberOfFiles int `xml:"numberOfFiles,attr"`
	InstallKBytes int `xml:"installKBytes,attr"`
}

// GeneratePackageInfo creates a PackageInfo XML file
// For binary packages, the package should be relocatable
func GeneratePackageInfo(outputPath, identifier, version, installLocation string, numFiles, sizeKB int, isBinaryMode bool) error {
	// Determine if package should be relocatable
	// Binary packages are typically relocatable
	isRelocatable := "false"
	if isBinaryMode {
		isRelocatable = "true"
		// For relocatable packages, keep the user's install-location (defaults to /usr/local/bin)
		// Don't override it - Suspicious Package warnings might be due to BOM structure, not install-location
	}

	pkgInfo := PackageInfo{
		// Omit XMLNs to match pkgbuild output (simpler XML)
		Overwrite:       "false", // Default to false to match pkgbuild
		Relocatable:     isRelocatable,
		FormatVersion:   "2",
		Identifier:      identifier,
		Version:         version,
		InstallLocation: installLocation,
		Auth:            "root",
		FollowSymLinks:  "false", // Match pkgbuild default
		// Omit PostInstallAction if "none" to match pkgbuild
		// Omit VolumeCheck to match pkgbuild (empty elements not included)
		Payload: PayloadInfo{
			NumberOfFiles: numFiles,
			InstallKBytes: sizeKB,
		},
	}

	file, err := os.Create(outputPath)
	if err != nil {
		return fmt.Errorf("failed to create PackageInfo file: %w", err)
	}
	defer file.Close()

	// Write PackageInfo manually to match pkgbuild output exactly:
	// - Specific attribute order
	// - Payload on separate line
	// - Self-closing payload tag
	// - Unix line endings (\n)

	// Write pkg-info opening tag with attributes in the exact order pkgbuild uses:
	// format-version, identifier, version, relocatable, overwrite-permissions, followSymLinks, install-location, auth
	fmt.Fprintf(file, `<pkg-info format-version="%s" identifier="%s" version="%s" relocatable="%s" overwrite-permissions="%s" followSymLinks="%s" install-location="%s" auth="%s">`,
		pkgInfo.FormatVersion,
		pkgInfo.Identifier,
		pkgInfo.Version,
		pkgInfo.Relocatable,
		pkgInfo.Overwrite,
		pkgInfo.FollowSymLinks,
		pkgInfo.InstallLocation,
		pkgInfo.Auth)

	// Write newline for payload (pkgbuild puts payload on separate line)
	fmt.Fprintf(file, "\n")

	// Write payload as self-closing tag (pkgbuild uses /> not </payload>)
	fmt.Fprintf(file, `<payload installKBytes="%d" numberOfFiles="%d"/>`,
		pkgInfo.Payload.InstallKBytes,
		pkgInfo.Payload.NumberOfFiles)

	// Write closing tag on new line (no trailing newline to match pkgbuild)
	fmt.Fprintf(file, "\n</pkg-info>")

	return nil
}
