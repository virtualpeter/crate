package pkg

import (
	"fmt"
	"os"
	"os/exec"
	"runtime"

	"github.com/virtualpeter/gobom"
)

// GenerateBOM selects a BOM writer independently of the XAR backend.
func GenerateBOM(inputDir, outputPath string) error {
	path, err := mkbomPath()
	if err != nil {
		return err
	}
	if path != "" {
		return generateWithMkBOM(path, inputDir, outputPath)
	}
	return gobom.WritePackageBOM(inputDir, outputPath)
}

// mkbomPath resolves CRATE_BOM_BACKEND. It returns mkbom's path, or "" for
// the Go writer. Unset selects gobom on every platform; mkbom is used only
// when requested and fails if unavailable.
func mkbomPath() (string, error) {
	switch backend := os.Getenv("CRATE_BOM_BACKEND"); backend {
	case "mkbom":
		if runtime.GOOS != "darwin" {
			return "", fmt.Errorf("mkbom backend requires macOS")
		}
		return findMkBOM()
	case "", "gobom":
		return "", nil
	default:
		return "", fmt.Errorf("unknown BOM backend: %s (valid options: mkbom, gobom)", backend)
	}
}

// findMkBOM looks for the mkbom command (macOS only)
func findMkBOM() (string, error) {
	// Check common locations for mkbom
	locations := []string{
		"/usr/bin/mkbom",
		"/usr/sbin/mkbom",
	}

	for _, path := range locations {
		if _, err := os.Stat(path); err == nil {
			return path, nil
		}
	}

	// Try PATH lookup
	if path, err := exec.LookPath("mkbom"); err == nil {
		return path, nil
	}

	return "", fmt.Errorf("mkbom not found")
}

// Keep mkbom's binary hard-link index; rebuilding from lsbom text loses it.
func generateWithMkBOM(mkbomPath, inputDir, outputPath string) error {
	cmd := exec.Command(mkbomPath, inputDir, outputPath)
	output, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("mkbom failed: %w\nOutput: %s", err, string(output))
	}
	return gobom.NormalizePackageOwners(outputPath)
}
