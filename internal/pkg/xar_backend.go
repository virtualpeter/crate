package pkg

import (
	"fmt"
	"os"
)

// XARBackend is an interface for XAR archive creation
type XARBackend interface {
	// Create creates a XAR archive from a directory containing package files
	// The inputDir should contain: Bom, PackageInfo, and Payload
	Create(inputDir, outputPath string) error
}

// BackendType represents the XAR backend type
type BackendType string

const (
	BackendXardoz BackendType = "xardoz"  // Pure Go implementation
	BackendLibxar BackendType = "libxar"  // macOS libxar (CGO)
)

// GetXARBackend returns the appropriate XAR backend based on environment and availability
func GetXARBackend() (XARBackend, BackendType, error) {
	// Check if backend is explicitly set via environment variable
	backendEnv := os.Getenv("CRATE_XAR_BACKEND")
	if backendEnv != "" {
		switch BackendType(backendEnv) {
		case BackendLibxar:
			backend, err := NewLibxarBackend()
			if err != nil {
				return nil, "", fmt.Errorf("failed to initialize libxar backend: %w (set CRATE_XAR_BACKEND=xardoz to use xardoz instead)", err)
			}
			return backend, BackendLibxar, nil
		case BackendXardoz:
			return NewXardozBackend(), BackendXardoz, nil
		default:
			return nil, "", fmt.Errorf("unknown XAR backend: %s (valid options: xardoz, libxar)", backendEnv)
		}
	}

	// Try to use libxar if available (macOS only)
	// This will return an error on non-macOS or if xar command is not available
	backend, err := NewLibxarBackend()
	if err == nil {
		return backend, BackendLibxar, nil
	}

	// Fall back to xardoz (pure Go, works everywhere)
	return NewXardozBackend(), BackendXardoz, nil
}

