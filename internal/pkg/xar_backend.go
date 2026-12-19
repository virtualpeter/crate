package pkg

import (
	"fmt"
	"io"
	"os"
)

// XARBackend is an interface for XAR archive creation
type XARBackend interface {
	// Create creates a XAR archive from a directory containing package files
	// The inputDir should contain: Bom, PackageInfo, and Payload
	Create(inputDir, outputPath string) error
}

// payloadStreamer is implemented by backends that write Payload directly
// into the package instead of reading a finished file. payload writes the
// gzip stream and may create the Bom file, which is read afterwards.
type payloadStreamer interface {
	Stream(outputPath string, payload func(io.Writer) error, bomPath, infoPath string) error
}

type scriptsStreamer interface {
	StreamScripts(outputPath string, payload func(io.Writer) error, bomPath, infoPath, scriptsPath string) error
}

// BackendType represents the XAR backend type
type BackendType string

const (
	BackendXardoz BackendType = "xardoz" // Pure Go implementation
	BackendLibxar BackendType = "libxar" // macOS xar command
)

// GetXARBackend resolves CRATE_XAR_BACKEND. Unset selects xardoz on every
// platform; libxar is used only when requested and fails if unavailable.
func GetXARBackend() (XARBackend, BackendType, error) {
	switch requested := BackendType(os.Getenv("CRATE_XAR_BACKEND")); requested {
	case BackendLibxar:
		backend, err := NewLibxarBackend()
		if err != nil {
			return nil, "", fmt.Errorf("failed to initialize libxar backend: %w (unset CRATE_XAR_BACKEND to use xardoz)", err)
		}
		return backend, BackendLibxar, nil
	case "", BackendXardoz:
	default:
		return nil, "", fmt.Errorf("unknown XAR backend: %s (valid options: xardoz, libxar)", requested)
	}
	return NewXardozBackend(), BackendXardoz, nil
}
