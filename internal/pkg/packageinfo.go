package pkg

import (
	"encoding/xml"
	"fmt"
	"os"
)

// PackageInfo represents the PackageInfo XML structure
type PackageInfo struct {
	XMLName          xml.Name    `xml:"pkg-info"`
	XMLNs            string      `xml:"xmlns,attr"`
	Overwrite        string      `xml:"overwrite-permissions,attr"`
	Relocatable      string      `xml:"relocatable,attr"`
	FormatVersion    string      `xml:"format-version,attr"`
	Identifier       string      `xml:"identifier,attr"`
	Version          string      `xml:"version,attr"`
	InstallLocation  string      `xml:"install-location,attr"`
	Auth             string      `xml:"auth,attr"`
	PostInstallAction string     `xml:"postinstall-action,attr,omitempty"`
	VolumeCheck      VolumeCheck `xml:"volume-check,omitempty"`
	Payload          PayloadInfo `xml:"payload"`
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
func GeneratePackageInfo(outputPath, identifier, version, installLocation string, numFiles, sizeKB int) error {
	pkgInfo := PackageInfo{
		XMLNs:            "http://www.apple.com/DTDs/PropertyList-1.0.dtd",
		Overwrite:        "true",
		Relocatable:      "false",
		FormatVersion:    "2",
		Identifier:       identifier,
		Version:          version,
		InstallLocation:  installLocation,
		Auth:             "root",
		PostInstallAction: "none",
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

	// Write XML declaration and DOCTYPE
	file.WriteString(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE pkg-info SYSTEM "file://localhost/System/Library/DTDs/PropertyList.dtd">
`)

	encoder := xml.NewEncoder(file)
	encoder.Indent("", "    ")

	if err := encoder.Encode(pkgInfo); err != nil {
		return fmt.Errorf("failed to encode PackageInfo: %w", err)
	}

	return nil
}

