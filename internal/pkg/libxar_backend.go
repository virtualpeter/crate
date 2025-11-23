//go:build darwin && !xardoz
// +build darwin,!xardoz

package pkg

import (
	"fmt"
	"os"
	"os/exec"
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
	// xar -c -f output.pkg -C input_dir Bom PackageInfo Payload
	
	// Change to input directory and create XAR archive
	// xar needs files to be specified relative to -C directory
	cmd := exec.Command("xar", "-c", "-f", outputPath, "-C", inputDir, "Bom", "PackageInfo", "Payload")
	
	// Set working directory to input directory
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

