package gobom

import (
	"fmt"
	"os"
	"time"
)

// BOM represents a Bill of Materials structure (legacy, kept for compatibility)
type BOM struct {
	Paths []BOMPath
	Files []BOMFile
}

// BOMPath represents a path entry in the BOM (legacy, kept for compatibility)
type BOMPath struct {
	Path     string
	FileRefs []uint32
}

// BOMFile represents a file entry in the BOM (legacy, kept for compatibility)
type BOMFile struct {
	Path        string
	Size        int64
	Permissions os.FileMode
	MD5         [16]byte
	UserID      uint32
	GroupID     uint32
	ModTime     time.Time
}

// Generate creates a BOM file from a directory structure using pure Go implementation
func Generate(inputDir, outputPath string) error {
	return WriteFullBOM(inputDir, outputPath)
}

// writeBOM is kept for backward compatibility but now uses the full format
// This function is deprecated - use Generate or writeFullBOM directly
func writeBOM(bom *BOM, outputPath string) error {
	// This is a legacy function - the new implementation doesn't use the BOM struct
	return fmt.Errorf("writeBOM is deprecated, use Generate or writeFullBOM")
}
