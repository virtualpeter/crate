package pkg

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// BuildConfig contains configuration for building a package
type BuildConfig struct {
	InputDir        string // Input directory (mutually exclusive with BinaryFile)
	BinaryFile      string // Binary file path (mutually exclusive with InputDir)
	BinaryPath      string // Install path for binary relative to InstallLocation (only used with BinaryFile)
	OutputPath      string
	Identifier      string
	Version         string
	InstallLocation string
}

// Build creates a macOS .pkg file from a directory or binary file
func Build(config BuildConfig) error {
	// Validate configuration
	if config.InputDir == "" && config.BinaryFile == "" {
		return fmt.Errorf("either InputDir or BinaryFile must be specified")
	}
	if config.InputDir != "" && config.BinaryFile != "" {
		return fmt.Errorf("InputDir and BinaryFile are mutually exclusive")
	}

	// Create temporary directory for package contents
	tmpDir, err := os.MkdirTemp("", "crate-pkg-*")
	if err != nil {
		return fmt.Errorf("failed to create temp directory: %w", err)
	}
	defer os.RemoveAll(tmpDir)

	var pkgRoot string
	isBinaryMode := config.BinaryFile != ""
	if isBinaryMode {
		// Handle binary file mode - stage binary directly without CLI staging area
		// For relocatable packages, files are staged relative to install location
		pkgRoot = filepath.Join(tmpDir, "pkgroot")
		if err := stageBinaryFile(config.BinaryFile, config.BinaryPath, config.InstallLocation, pkgRoot); err != nil {
			return fmt.Errorf("failed to stage binary file: %w", err)
		}
	} else {
		// Handle directory mode (existing behavior)
		pkgRoot = filepath.Join(tmpDir, "pkgroot")
		if err := copyDirectory(config.InputDir, pkgRoot); err != nil {
			return fmt.Errorf("failed to copy input directory: %w", err)
		}
	}

	// Create Payload
	payloadPath := filepath.Join(tmpDir, "Payload")
	numFiles, sizeKB, err := CreatePayload(pkgRoot, payloadPath)
	if err != nil {
		return fmt.Errorf("failed to create payload: %w", err)
	}

	// Create BOM
	bomPath := filepath.Join(tmpDir, "Bom")
	if err := GenerateBOM(pkgRoot, bomPath); err != nil {
		return fmt.Errorf("failed to create BOM: %w", err)
	}

	// Create PackageInfo
	// For binary mode, package should be relocatable
	packageInfoPath := filepath.Join(tmpDir, "PackageInfo")
	if err := GeneratePackageInfo(packageInfoPath, config.Identifier, config.Version,
		config.InstallLocation, numFiles, int(sizeKB), isBinaryMode); err != nil {
		return fmt.Errorf("failed to create PackageInfo: %w", err)
	}

	// Create XAR archive using selected backend
	backend, backendType, err := GetXARBackend()
	if err != nil {
		return fmt.Errorf("failed to get XAR backend: %w", err)
	}

	fmt.Printf("Using XAR backend: %s\n", backendType)
	if err := backend.Create(tmpDir, config.OutputPath); err != nil {
		return fmt.Errorf("failed to create XAR archive: %w", err)
	}

	return nil
}

func copyDirectory(src, dst string) error {
	return filepath.Walk(src, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}

		relPath, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}

		dstPath := filepath.Join(dst, relPath)

		if info.IsDir() {
			return os.MkdirAll(dstPath, info.Mode())
		}

		return copyFile(path, dstPath)
	})
}

func copyFile(src, dst string) error {
	// Ensure destination directory exists
	dstDir := filepath.Dir(dst)
	if err := os.MkdirAll(dstDir, 0755); err != nil {
		return fmt.Errorf("failed to create destination directory: %w", err)
	}

	srcFile, err := os.Open(src)
	if err != nil {
		return fmt.Errorf("failed to open source file: %w", err)
	}
	defer srcFile.Close()

	dstFile, err := os.Create(dst)
	if err != nil {
		return fmt.Errorf("failed to create destination file: %w", err)
	}
	defer dstFile.Close()

	if _, err := io.Copy(dstFile, srcFile); err != nil {
		return fmt.Errorf("failed to copy file: %w", err)
	}

	// Copy file mode
	srcInfo, err := srcFile.Stat()
	if err == nil {
		if err := os.Chmod(dst, srcInfo.Mode()); err != nil {
			return fmt.Errorf("failed to set file mode: %w", err)
		}
	}

	return nil
}

// stageBinaryFile stages a binary file in the package root
// For relocatable packages, files are staged relative to the install location
// If install location is /usr/local/bin, the binary should be at ./crate (not ./usr/local/bin/crate)
func stageBinaryFile(binaryPath, binaryName, installLocation, pkgRoot string) error {
	// Determine binary name
	if binaryName == "" {
		binaryName = filepath.Base(binaryPath)
	}

	// For relocatable packages, files should be at the root of pkgRoot (relative to install location)
	// The install location (/usr/local/bin) will be prepended by the installer
	// So we just need to place the binary as "crate" in pkgRoot
	stagingPath := binaryName

	// Create full path in pkg root
	fullPath := filepath.Join(pkgRoot, stagingPath)

	// Ensure pkgRoot exists
	if err := os.MkdirAll(pkgRoot, 0755); err != nil {
		return fmt.Errorf("failed to create pkg root: %w", err)
	}

	// Copy binary file
	if err := copyFile(binaryPath, fullPath); err != nil {
		return fmt.Errorf("failed to copy binary: %w", err)
	}

	// Make binary executable
	if err := os.Chmod(fullPath, 0755); err != nil {
		return fmt.Errorf("failed to set binary permissions: %w", err)
	}

	return nil
}
