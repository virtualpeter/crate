//go:build !darwin || xardoz || !libxar
// +build !darwin xardoz !libxar

package pkg

import (
	"github.com/virtualpeter/xardoz"
)

// xardozBackend implements XARBackend using the pure Go xardoz library
type xardozBackend struct{}

// NewXardozBackend creates a new xardoz-based XAR backend
func NewXardozBackend() XARBackend {
	return &xardozBackend{}
}

// Create creates a XAR archive using xardoz
func (b *xardozBackend) Create(inputDir, outputPath string) error {
	return xardoz.Create(inputDir, outputPath)
}

