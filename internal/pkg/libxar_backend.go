//go:build darwin && !xardoz
// +build darwin,!xardoz

package pkg

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
)

// libxarBackend implements XARBackend using macOS xar command-line tool
// This uses the system xar tool which uses libxar under the hood
type libxarBackend struct{}

// NewLibxarBackend creates a new libxar-based XAR backend
// Returns error if xar command is not available (e.g., not on macOS or not installed)
func NewLibxarBackend() (XARBackend, error) {
	// Check if xar command is available
	if _, err := exec.LookPath("xar"); err != nil {
		return nil, fmt.Errorf("xar command not found: %w", err)
	}

	return &libxarBackend{}, nil
}

// Create creates a XAR archive using macOS xar command
func (b *libxarBackend) Create(inputDir, outputPath string) error {
	// Installer reads the gzip stream directly at Payload's XAR heap offset.
	// A second layer of compression works in xar but breaks pkgutil.
	args := []string{"-c", "-f", outputPath, "--no-compress=^Payload$", "--no-compress=^Scripts$", "Bom", "PackageInfo", "Payload"}
	if _, err := os.Stat(filepath.Join(inputDir, "Scripts")); err == nil {
		args = append(args, "Scripts")
	}
	cmd := exec.Command("xar", args...)
	cmd.Dir = inputDir

	// Capture output for debugging
	output, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("failed to create XAR archive using xar command: %w\nOutput: %s", err, string(output))
	}

	// Verify output file was created
	if _, err := os.Stat(outputPath); os.IsNotExist(err) {
		return fmt.Errorf("XAR archive was not created: %s", outputPath)
	}

	return nil
}
