package pkg

import (
	"compress/gzip"
	"fmt"
	"os"

	"github.com/virtualpeter/c1p0"
)

// CreatePayload creates a gzip-compressed cpio archive from a directory
func CreatePayload(inputDir, outputPath string) (int, int64, error) {
	outputFile, err := os.Create(outputPath)
	if err != nil {
		return 0, 0, fmt.Errorf("failed to create payload file: %w", err)
	}
	gzWriter := gzip.NewWriter(outputFile)
	gzWriter.Header.OS = 3 // Unix
	count, size, err := c1p0.CreatePackageArchive(inputDir, gzWriter)
	gzipErr := gzWriter.Close()
	fileErr := outputFile.Close()
	if err != nil {
		return 0, 0, fmt.Errorf("failed to create cpio archive: %w", err)
	}
	if gzipErr != nil {
		return 0, 0, gzipErr
	}
	if fileErr != nil {
		return 0, 0, fileErr
	}
	// pkgbuild reports whole KiB of uncompressed, block-padded CPIO.
	return count, size / 1024, nil
}
