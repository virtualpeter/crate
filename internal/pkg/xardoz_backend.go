package pkg

import (
	"errors"
	"io"
	"os"

	"github.com/virtualpeter/xardoz"
)

// Always include the Go writer for explicit selection and native fallback.
type xardozBackend struct{}

// NewXardozBackend creates a new xardoz-based XAR backend
func NewXardozBackend() XARBackend {
	return &xardozBackend{}
}

// Create creates a XAR archive using xardoz
func (b *xardozBackend) Create(inputDir, outputPath string) error {
	return xardoz.Create(inputDir, outputPath)
}

// Stream writes Payload straight into the package, then adds the Bom and
// PackageInfo files, which payload may create.
func (b *xardozBackend) Stream(outputPath string, payload func(io.Writer) error, bomPath, infoPath string) error {
	return b.StreamScripts(outputPath, payload, bomPath, infoPath, "")
}

func (b *xardozBackend) StreamScripts(outputPath string, payload func(io.Writer) error, bomPath, infoPath, scriptsPath string) error {
	w, err := xardoz.NewWriter(outputPath)
	if err != nil {
		return err
	}
	if err := payload(w); err != nil {
		return errors.Join(err, w.Abort())
	}
	bom, err := os.Open(bomPath)
	if err != nil {
		return errors.Join(err, w.Abort())
	}
	defer bom.Close()
	info, err := os.Open(infoPath)
	if err != nil {
		return errors.Join(err, w.Abort())
	}
	defer info.Close()
	if scriptsPath == "" {
		return w.Finish(bom, info)
	}
	scripts, err := os.Open(scriptsPath)
	if err != nil {
		return errors.Join(err, w.Abort())
	}
	defer scripts.Close()
	return w.Finish(bom, info, scripts)
}
