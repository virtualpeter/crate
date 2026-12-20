package pkg

import (
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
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
	MinimumSystem      string      `xml:"minimumSystemVersion,attr,omitempty"`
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

// Rules are the install behaviours pkgbuild takes from --component-plist,
// plus the PackageInfo attributes it always writes. The zero value is
// pkgbuild's default. Bundle rules apply to top-level bundles.
type Rules struct {
	PostInstallAction  string // "none" (default), "logout", "restart" or "shutdown"
	Auth               string // "root" (default) or "none"
	KeepPermissions    bool   // Leave existing permissions alone: overwrite-permissions="false"
	Relocatable        bool   // Find and update bundles the user has moved: BundleIsRelocatable
	NoVersionCheck     bool   // Install over a newer bundle: BundleIsVersionChecked false
	BundleOverwrite    string // "upgrade" (default), "update" or "none": BundleOverwriteAction
	NoStrictIdentifier bool   // Allow a different bundle at the path: BundleHasStrictIdentifier false
}

func oneOf(name, value string, valid ...string) error {
	if value == "" || slices.Contains(valid, value) {
		return nil
	}
	return fmt.Errorf("invalid %s %q (valid options: %s)", name, value, strings.Join(valid, ", "))
}

// Validate reports an unknown option value.
func (r Rules) Validate() error {
	return errors.Join(
		oneOf("postinstall action", r.PostInstallAction, "none", "logout", "restart", "shutdown"),
		oneOf("auth", r.Auth, "root", "none"),
		oneOf("bundle overwrite action", r.BundleOverwrite, "upgrade", "update", "none"),
	)
}

func or(value, def string) string {
	if value == "" {
		return def
	}
	return value
}

// NewPackageInfo returns pkgbuild's defaults: payload permissions replace
// existing ones, nothing is relocated, top-level bundles are version-checked
// and upgraded, and app bundles must keep their identifier.
func NewPackageInfo(identifier, version, installLocation string, payload PayloadInfo, bundles []Bundle) PackageInfo {
	return newPackageInfo(identifier, version, installLocation, payload, bundles, nil, Rules{})
}

func newPackageInfo(identifier, version, installLocation string, payload PayloadInfo, bundles []Bundle, scripts *Scripts, rules Rules) PackageInfo {
	info := PackageInfo{
		Overwrite:         strconv.FormatBool(!rules.KeepPermissions),
		Relocatable:       "false",
		Identifier:        identifier,
		PostInstallAction: or(rules.PostInstallAction, "none"),
		Version:           version,
		FormatVersion:     "2",
		InstallLocation:   installLocation,
		Auth:              or(rules.Auth, "root"),
		Payload:           payload,
		Scripts:           scripts,
	}
	for _, b := range bundles {
		info.Bundles = append(info.Bundles, BundleRef{b.Path, b.Identifier, b.ShortVersion, b.Version})
		id := BundleID{b.Identifier}
		if !b.Nested {
			if !rules.NoVersionCheck {
				info.BundleVersion.Bundles = append(info.BundleVersion.Bundles, id)
			}
			switch or(rules.BundleOverwrite, "upgrade") {
			case "upgrade":
				info.UpgradeBundle.Bundles = append(info.UpgradeBundle.Bundles, id)
			case "update":
				info.UpdateBundle.Bundles = append(info.UpdateBundle.Bundles, id)
			}
			if rules.Relocatable {
				info.Relocate.Bundles = append(info.Relocate.Bundles, id)
			}
		}
		if b.isApp() && !rules.NoStrictIdentifier {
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
