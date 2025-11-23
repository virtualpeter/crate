package pkg

import (
	"encoding/xml"
	"fmt"
	"os"
	"path/filepath"
)

// Plist represents a macOS property list (plist) structure
type Plist struct {
	XMLName xml.Name `xml:"plist"`
	Dict    Dict     `xml:"dict"`
}

// Dict represents a dictionary in a plist
type Dict struct {
	Key    []string `xml:"key"`
	String []string `xml:"string"`
}

// ParseInfoPlist parses a macOS Info.plist file and extracts version and identifier
// Supports XML format plist files (binary plists are not supported)
func ParseInfoPlist(appPath string) (version, identifier string, err error) {
	// Construct path to Info.plist in app bundle
	infoPlistPath := filepath.Join(appPath, "Contents", "Info.plist")
	
	// Check if path exists
	if _, err := os.Stat(infoPlistPath); os.IsNotExist(err) {
		return "", "", fmt.Errorf("Info.plist not found at %s (is this a valid .app bundle?)", infoPlistPath)
	}
	
	// Read Info.plist file
	data, err := os.ReadFile(infoPlistPath)
	if err != nil {
		return "", "", fmt.Errorf("failed to read Info.plist: %w", err)
	}
	
	// Check if it's a binary plist (starts with "bplist")
	if len(data) >= 6 && string(data[0:6]) == "bplist" {
		return "", "", fmt.Errorf("binary plist format is not supported (Info.plist must be in XML format)")
	}
	
	// Parse XML plist
	var plist Plist
	if err := xml.Unmarshal(data, &plist); err != nil {
		return "", "", fmt.Errorf("failed to parse Info.plist XML: %w", err)
	}
	
	// Extract version and identifier from key-value pairs
	// Info.plist uses alternating key-value pairs in a dict
	// Keys and strings are in separate arrays that alternate
	
	identifier = ""
	version = ""
	
	// Iterate through keys and find corresponding string values
	for i, key := range plist.Dict.Key {
		// The string at index i corresponds to the key at index i
		if i < len(plist.Dict.String) {
			switch key {
			case "CFBundleIdentifier":
				identifier = plist.Dict.String[i]
			case "CFBundleShortVersionString":
				version = plist.Dict.String[i]
			case "CFBundleVersion":
				// Only use CFBundleVersion if CFBundleShortVersionString wasn't found
				if version == "" {
					version = plist.Dict.String[i]
				}
			}
		}
	}
	
	if identifier == "" {
		return "", "", fmt.Errorf("CFBundleIdentifier not found in Info.plist")
	}
	if version == "" {
		version = "1.0.0" // Default version if not found
	}
	
	return version, identifier, nil
}

