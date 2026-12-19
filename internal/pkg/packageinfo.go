package pkg

import (
	"encoding/xml"
	"os"
)

// PackageInfo is the component package metadata read by Installer.
type PackageInfo struct {
	XMLName            xml.Name    `xml:"pkg-info"`
	Overwrite          string      `xml:"overwrite-permissions,attr"`
	Relocatable        string      `xml:"relocatable,attr"`
	Identifier         string      `xml:"identifier,attr"`
	PostInstallAction  string      `xml:"postinstall-action,attr"`
	Version            string      `xml:"version,attr"`
	FormatVersion      string      `xml:"format-version,attr"`
	InstallLocation    string      `xml:"install-location,attr"`
	Auth               string      `xml:"auth,attr"`
	Payload            PayloadInfo `xml:"payload"`
	Bundles            []BundleRef `xml:"bundle"`
	BundleVersion      BundleList  `xml:"bundle-version"`
	UpgradeBundle      BundleList  `xml:"upgrade-bundle"`
	UpdateBundle       BundleList  `xml:"update-bundle"`
	AtomicUpdateBundle BundleList  `xml:"atomic-update-bundle"`
	StrictIdentifier   BundleList  `xml:"strict-identifier"`
	Relocate           BundleList  `xml:"relocate"`
	Scripts            *Scripts    `xml:"scripts,omitempty"`
}

// Scripts names the top-level install scripts. pkgbuild on this macOS records
// preinstall and postinstall; other files in the scripts directory are archived
// for those scripts to use.
type Scripts struct {
	Preinstall  *Script `xml:"preinstall,omitempty"`
	Postinstall *Script `xml:"postinstall,omitempty"`
}

// Script is one script reference relative to the Scripts archive root.
type Script struct {
	File    string `xml:"file,attr"`
	Timeout string `xml:"timeout,attr,omitempty"`
}

// PayloadInfo records the payload entry count and estimated installed size.
type PayloadInfo struct {
	NumberOfFiles int   `xml:"numberOfFiles,attr"`
	InstallKBytes int64 `xml:"installKBytes,attr"`
}

// BundleRef describes one bundle in the payload.
type BundleRef struct {
	Path         string `xml:"path,attr"`
	ID           string `xml:"id,attr"`
	ShortVersion string `xml:"CFBundleShortVersionString,attr,omitempty"`
	Version      string `xml:"CFBundleVersion,attr,omitempty"`
}

// BundleList names the bundles a rule applies to.
type BundleList struct {
	Bundles []BundleID `xml:"bundle"`
}

// BundleID refers to a bundle by identifier.
type BundleID struct {
	ID string `xml:"id,attr"`
}

// NewPackageInfo returns pkgbuild's defaults: payload permissions replace
// existing ones, nothing is relocated, top-level bundles are version-checked
// and upgraded, and app bundles must keep their identifier.
func NewPackageInfo(identifier, version, installLocation string, payload PayloadInfo, bundles []Bundle) PackageInfo {
	return newPackageInfo(identifier, version, installLocation, payload, bundles, nil)
}

func newPackageInfo(identifier, version, installLocation string, payload PayloadInfo, bundles []Bundle, scripts *Scripts) PackageInfo {
	info := PackageInfo{
		Overwrite:         "true",
		Relocatable:       "false",
		Identifier:        identifier,
		PostInstallAction: "none",
		Version:           version,
		FormatVersion:     "2",
		InstallLocation:   installLocation,
		Auth:              "root",
		Payload:           payload,
		Scripts:           scripts,
	}
	for _, b := range bundles {
		info.Bundles = append(info.Bundles, BundleRef{b.Path, b.Identifier, b.ShortVersion, b.Version})
		id := BundleID{b.Identifier}
		if !b.Nested {
			info.BundleVersion.Bundles = append(info.BundleVersion.Bundles, id)
			info.UpgradeBundle.Bundles = append(info.UpgradeBundle.Bundles, id)
		}
		if b.isApp() {
			info.StrictIdentifier.Bundles = append(info.StrictIdentifier.Bundles, id)
		}
	}
	return info
}

// WritePackageInfo writes the XML document in a single write so that write
// and close errors both reach the caller.
func WritePackageInfo(outputPath string, info PackageInfo) error {
	doc, err := xml.MarshalIndent(info, "", "    ")
	if err != nil {
		return err
	}
	doc = append([]byte(`<?xml version="1.0" encoding="utf-8"?>`+"\n"), doc...)
	return os.WriteFile(outputPath, append(doc, '\n'), 0666)
}
