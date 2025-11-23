package pkg

import (
	"compress/gzip"
	"fmt"
	"os"
	"path/filepath"
)

// CreatePayload creates a gzip-compressed cpio archive from a directory
func CreatePayload(inputDir, outputPath string) (int, int64, error) {
	outputFile, err := os.Create(outputPath)
	if err != nil {
		return 0, 0, fmt.Errorf("failed to create payload file: %w", err)
	}
	defer outputFile.Close()

	// Wrap with gzip
	gzWriter := gzip.NewWriter(outputFile)
	defer gzWriter.Close()

	// Count files and calculate size
	var fileCount int
	var totalSize int64

	err = filepath.Walk(inputDir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}

		if !info.IsDir() {
			fileCount++
			totalSize += info.Size()
		}

		return nil
	})

	if err != nil {
		return 0, 0, fmt.Errorf("failed to walk directory: %w", err)
	}

	// Create cpio archive
	if err := CreateCPIOArchive(inputDir, gzWriter); err != nil {
		return 0, 0, fmt.Errorf("failed to create cpio archive: %w", err)
	}

	// Close gzip writer
	if err := gzWriter.Close(); err != nil {
		return 0, 0, fmt.Errorf("failed to close gzip writer: %w", err)
	}

	// Get the final size
	finalSize := int64(0)
	if stat, err := outputFile.Stat(); err == nil {
		finalSize = stat.Size()
	}

	// Return size in KB
	sizeKB := finalSize / 1024
	if finalSize%1024 != 0 {
		sizeKB++
	}

	return fileCount, sizeKB, nil
}

