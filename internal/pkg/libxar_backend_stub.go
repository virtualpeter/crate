//go:build !darwin || xardoz

package pkg

import "errors"

// NewLibxarBackend is unavailable outside native-enabled macOS builds.
func NewLibxarBackend() (XARBackend, error) {
	return nil, errors.New("libxar requires macOS and a build without the xardoz tag")
}
