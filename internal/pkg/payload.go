package pkg

import "io"

// CreatePayload writes a gzip-compressed odc CPIO archive of a directory and
// returns its entry count, including ".".
func CreatePayload(inputDir, outputPath string) (int, error) {
	m, err := scanDirectory(inputDir, false)
	if err != nil {
		return 0, err
	}
	if err := writePayloadFile(outputPath, func(w io.Writer) error { return m.writePayload(w, false) }); err != nil {
		return 0, err
	}
	return len(m.nodes), nil
}

// InstallKBytes estimates a directory's installed size as pkgbuild does; see
// manifest.installKBytes. With component, the root is not counted.
func InstallKBytes(root string, component bool) (int64, error) {
	m, err := scanDirectory(root, false)
	if err != nil {
		return 0, err
	}
	m.component = component
	return m.installKBytes(), nil
}
