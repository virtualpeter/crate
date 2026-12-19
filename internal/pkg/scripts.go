package pkg

import (
	"fmt"
	"os"
)

const scriptTimeout = "600"

// writeScriptsArchive writes the gzip odc CPIO that pkgbuild stores as Scripts.
func writeScriptsArchive(dir string, xattrs bool) (path string, scripts *Scripts, err error) {
	m, err := scanScripts(dir)
	if err != nil {
		return "", nil, err
	}
	if xattrs {
		if err := m.attachSidecars(); err != nil {
			return "", nil, err
		}
	}
	f, err := os.CreateTemp("", "crate-scripts-*")
	if err != nil {
		return "", nil, err
	}
	path = f.Name()
	// writePayload already emits a gzip member, matching Payload.
	writeErr := m.writePayload(f, false)
	fileErr := f.Close()
	if writeErr != nil || fileErr != nil {
		os.Remove(path)
		if writeErr != nil {
			return "", nil, writeErr
		}
		return "", nil, fileErr
	}
	pre, post := scriptNames(m)
	if pre || post {
		scripts = &Scripts{}
		if pre {
			scripts.Preinstall = &Script{File: "./preinstall", Timeout: scriptTimeout}
		}
		if post {
			scripts.Postinstall = &Script{File: "./postinstall", Timeout: scriptTimeout}
		}
	}
	return path, scripts, nil
}

func validateScriptsDir(dir string) error {
	info, err := os.Stat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("%s: expected a scripts directory", dir)
	}
	return nil
}
