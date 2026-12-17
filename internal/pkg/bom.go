package pkg

import (
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"

	"github.com/virtualpeter/gobom"
)

// GenerateBOM selects a BOM writer independently of the XAR backend.
func GenerateBOM(inputDir, outputPath string) error {
	backend := os.Getenv("CRATE_BOM_BACKEND")
	switch backend {
	case "", "mkbom":
		if runtime.GOOS == "darwin" {
			path, err := findMkBOM()
			if err == nil {
				return generateWithMkBOM(path, inputDir, outputPath)
			}
			if backend == "mkbom" {
				return err
			}
		} else if backend == "mkbom" {
			return fmt.Errorf("mkbom backend requires macOS")
		}
	case "gobom":
	default:
		return fmt.Errorf("unknown BOM backend: %s (valid options: mkbom, gobom)", backend)
	}
	return gobom.WritePackageBOM(inputDir, outputPath)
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

// generateWithMkBOM uses the macOS mkbom tool to create a proper BOM file
// All entries will have UID/GID set to 0/0 (root/wheel) regardless of actual file ownership
func generateWithMkBOM(mkbomPath, inputDir, outputPath string) error {
	// First, create a temporary BOM to get the file structure
	tmpBom := outputPath + ".tmp"
	cmd := exec.Command(mkbomPath, inputDir, tmpBom)
	output, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("mkbom failed: %w\nOutput: %s", err, string(output))
	}
	defer os.Remove(tmpBom)

	// Read the BOM using lsbom
	lsbomCmd := exec.Command("lsbom", tmpBom)
	lsbomOutput, err := lsbomCmd.Output()
	if err != nil {
		return fmt.Errorf("lsbom failed: %w\nOutput: %s", err, string(lsbomOutput))
	}

	// Parse lsbom output and modify UID/GID to 0/0
	// Format: path\tmode\tuid/gid\tsize\tchecksum
	// For directories: path\tmode\tuid/gid
	lsbomStr := string(lsbomOutput)
	// Handle both Unix (\n) and Windows (\r\n) line endings
	lsbomStr = strings.ReplaceAll(lsbomStr, "\r\n", "\n")
	lines := strings.Split(lsbomStr, "\n")
	var modifiedLines []string
	for _, line := range lines {
		// Don't trim trailing whitespace - might be part of format
		line = strings.TrimRight(line, "\r")
		if line == "" {
			continue
		}

		parts := strings.Split(line, "\t")
		if len(parts) < 3 {
			// Skip malformed lines
			continue
		}

		// Reconstruct line with UID/GID set to 0/0
		newLine := parts[0] + "\t" + parts[1] + "\t0/0"
		if len(parts) > 3 {
			// File entry - include size and checksum
			newLine += "\t" + strings.Join(parts[3:], "\t")
		}
		modifiedLines = append(modifiedLines, newLine)
	}

	// Ensure we have at least the root directory entry
	if len(modifiedLines) == 0 {
		return fmt.Errorf("no entries found in BOM")
	}

	// Write modified filelist to temp file
	tmpFilelist, err := os.CreateTemp("", "crate-bom-*.txt")
	if err != nil {
		return fmt.Errorf("failed to create temp filelist: %w", err)
	}
	defer os.Remove(tmpFilelist.Name())
	defer tmpFilelist.Close()

	// Join with newlines - ensure trailing newline for mkbom compatibility
	filelistContent := strings.Join(modifiedLines, "\n")
	if filelistContent != "" && !strings.HasSuffix(filelistContent, "\n") {
		filelistContent += "\n"
	}
	if _, err := tmpFilelist.WriteString(filelistContent); err != nil {
		return fmt.Errorf("failed to write filelist: %w", err)
	}
	if err := tmpFilelist.Sync(); err != nil {
		return fmt.Errorf("failed to sync filelist: %w", err)
	}
	if err := tmpFilelist.Close(); err != nil {
		return fmt.Errorf("failed to close filelist: %w", err)
	}

	// Create final BOM using mkbom -i with modified filelist
	cmd = exec.Command(mkbomPath, "-i", tmpFilelist.Name(), outputPath)
	output, err = cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("mkbom -i failed: %w\nOutput: %s", err, string(output))
	}

	return nil
}
