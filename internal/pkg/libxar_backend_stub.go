//go:build !darwin || xardoz
// +build !darwin xardoz

package pkg

import (
	"fmt"
)

// libxarBackend implements XARBackend using macOS libxar (stub for non-macOS builds)
type libxarBackend struct{}

// NewLibxarBackend creates a new libxar-based XAR backend
// Returns error if libxar is not available (e.g., not on macOS or not installed)
func NewLibxarBackend() (XARBackend, error) {
	return nil, fmt.Errorf("libxar backend is not available (requires macOS and libxar build tag)")
}

