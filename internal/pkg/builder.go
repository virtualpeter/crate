package pkg

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// BuildConfig contains configuration for building a package
type BuildConfig struct {
	InputDir        string
	OutputPath      string
	Identifier      string
	Version         string
	InstallLocation string
}

// Build creates a macOS .pkg file from a directory
func Build(config BuildConfig) error {
	// Create temporary directory for package contents
	tmpDir, err := os.MkdirTemp("", "crate-pkg-*")
	if err != nil {
		return fmt.Errorf("failed to create temp directory: %w", err)
	}
	defer os.RemoveAll(tmpDir)

	pkgRoot := filepath.Join(tmpDir, "pkgroot")

	// Copy input directory to pkgroot
	if err := copyDirectory(config.InputDir, pkgRoot); err != nil {
		return fmt.Errorf("failed to copy input directory: %w", err)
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
	packageInfoPath := filepath.Join(tmpDir, "PackageInfo")
	if err := GeneratePackageInfo(packageInfoPath, config.Identifier, config.Version,
		config.InstallLocation, numFiles, int(sizeKB)); err != nil {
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

