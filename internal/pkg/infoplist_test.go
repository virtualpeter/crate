package pkg

import (
	"os"
	"path/filepath"
	"testing"
)

func TestParseInfoPlist(t *testing.T) {
	// Create a temporary directory with a mock Info.plist
	tmpDir := t.TempDir()
	appPath := filepath.Join(tmpDir, "TestApp.app")
	contentsPath := filepath.Join(appPath, "Contents")
	infoPlistPath := filepath.Join(contentsPath, "Info.plist")
	
	// Create directory structure
	if err := os.MkdirAll(contentsPath, 0755); err != nil {
		t.Fatalf("Failed to create app bundle structure: %v", err)
	}
	
	// Create a simple XML plist
	plistXML := `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>CFBundleIdentifier</key>
	<string>com.example.testapp</string>
	<key>CFBundleShortVersionString</key>
	<string>2.5.0</string>
	<key>CFBundleVersion</key>
	<string>42</string>
</dict>
</plist>`
	
	if err := os.WriteFile(infoPlistPath, []byte(plistXML), 0644); err != nil {
		t.Fatalf("Failed to write Info.plist: %v", err)
	}
	
	// Test parsing
	version, identifier, err := ParseInfoPlist(appPath)
	if err != nil {
		t.Fatalf("ParseInfoPlist failed: %v", err)
	}
	
	if identifier != "com.example.testapp" {
		t.Errorf("Expected identifier 'com.example.testapp', got '%s'", identifier)
	}
	
	if version != "2.5.0" {
		t.Errorf("Expected version '2.5.0', got '%s'", version)
	}
}

func TestParseInfoPlistWithCFBundleVersion(t *testing.T) {
	// Test when only CFBundleVersion is present (no CFBundleShortVersionString)
	tmpDir := t.TempDir()
	appPath := filepath.Join(tmpDir, "TestApp.app")
	contentsPath := filepath.Join(appPath, "Contents")
	infoPlistPath := filepath.Join(contentsPath, "Info.plist")
	
	if err := os.MkdirAll(contentsPath, 0755); err != nil {
		t.Fatalf("Failed to create app bundle structure: %v", err)
	}
	
	plistXML := `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>CFBundleIdentifier</key>
	<string>com.example.testapp</string>
	<key>CFBundleVersion</key>
	<string>1.2.3</string>
</dict>
</plist>`
	
	if err := os.WriteFile(infoPlistPath, []byte(plistXML), 0644); err != nil {
		t.Fatalf("Failed to write Info.plist: %v", err)
	}
	
	version, identifier, err := ParseInfoPlist(appPath)
	if err != nil {
		t.Fatalf("ParseInfoPlist failed: %v", err)
	}
	
	if identifier != "com.example.testapp" {
		t.Errorf("Expected identifier 'com.example.testapp', got '%s'", identifier)
	}
	
	if version != "1.2.3" {
		t.Errorf("Expected version '1.2.3', got '%s'", version)
	}
}

func TestParseInfoPlistMissingInfo(t *testing.T) {
	tmpDir := t.TempDir()
	appPath := filepath.Join(tmpDir, "TestApp.app")
	contentsPath := filepath.Join(appPath, "Contents")
	infoPlistPath := filepath.Join(contentsPath, "Info.plist")
	
	if err := os.MkdirAll(contentsPath, 0755); err != nil {
		t.Fatalf("Failed to create app bundle structure: %v", err)
	}
	
	plistXML := `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>CFBundleName</key>
	<string>TestApp</string>
</dict>
</plist>`
	
	if err := os.WriteFile(infoPlistPath, []byte(plistXML), 0644); err != nil {
		t.Fatalf("Failed to write Info.plist: %v", err)
	}
	
	_, _, err := ParseInfoPlist(appPath)
	if err == nil {
		t.Fatal("Expected error when CFBundleIdentifier is missing")
	}
	
	if err.Error() != "CFBundleIdentifier not found in Info.plist" {
		t.Errorf("Expected error about missing CFBundleIdentifier, got: %v", err)
	}
}

