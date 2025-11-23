package pkg

import (
	"bytes"
	"crypto/md5"
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// BOM represents a Bill of Materials structure
type BOM struct {
	Paths []BOMPath
	Files []BOMFile
}

// BOMPath represents a path entry in the BOM
type BOMPath struct {
	Path     string
	FileRefs []uint32
}

// BOMFile represents a file entry in the BOM
type BOMFile struct {
	Path        string
	Size        int64
	Permissions os.FileMode
	MD5         [16]byte
	UserID      uint32
	GroupID     uint32
	ModTime     time.Time
}

// GenerateBOM creates a BOM file from a directory structure
func GenerateBOM(inputDir, outputPath string) error {
	bom := &BOM{
		Paths: []BOMPath{},
		Files: []BOMFile{},
	}

	err := filepath.Walk(inputDir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}

		relPath, err := filepath.Rel(inputDir, path)
		if err != nil {
			return err
		}

		if relPath == "." {
			return nil
		}

		pkgPath := filepath.ToSlash(relPath)

		if info.IsDir() {
			bom.Paths = append(bom.Paths, BOMPath{
				Path:     pkgPath,
				FileRefs: []uint32{},
			})
		} else {
			var fileMD5 [16]byte
			if data, err := os.ReadFile(path); err == nil {
				fileMD5 = md5.Sum(data)
			}

			bom.Files = append(bom.Files, BOMFile{
				Path:        pkgPath,
				Size:        info.Size(),
				Permissions: info.Mode().Perm(),
				MD5:         fileMD5,
				UserID:      0, // root
				GroupID:     0, // wheel
				ModTime:     info.ModTime(),
			})
		}

		return nil
	})

	if err != nil {
		return fmt.Errorf("failed to walk directory for BOM: %w", err)
	}

	return writeBOM(bom, outputPath)
}

// writeBOM writes a BOM file in the binary format expected by macOS
// Note: This is a simplified implementation. Full BOM format is complex.
func writeBOM(bom *BOM, outputPath string) error {
	file, err := os.Create(outputPath)
	if err != nil {
		return fmt.Errorf("failed to create BOM file: %w", err)
	}
	defer file.Close()

	var buf bytes.Buffer

	// Write BOM header (simplified structure)
	// Real BOM format includes multiple tables and indices
	header := []byte("BOMStore")
	buf.Write(header)
	buf.Write(make([]byte, 24)) // Reserved space

	// Write file count
	binary.Write(&buf, binary.BigEndian, uint32(len(bom.Files)))

	// Write path count
	binary.Write(&buf, binary.BigEndian, uint32(len(bom.Paths)))

	// Write file entries (simplified)
	for _, bomFile := range bom.Files {
		pathBytes := []byte(bomFile.Path + "\x00")
		binary.Write(&buf, binary.BigEndian, uint32(len(pathBytes)))
		buf.Write(pathBytes)
		binary.Write(&buf, binary.BigEndian, uint64(bomFile.Size))
		buf.Write(bomFile.MD5[:])
		binary.Write(&buf, binary.BigEndian, uint32(bomFile.Permissions))
	}

	// Write path entries
	for _, bomPath := range bom.Paths {
		pathBytes := []byte(bomPath.Path + "\x00")
		binary.Write(&buf, binary.BigEndian, uint32(len(pathBytes)))
		buf.Write(pathBytes)
		binary.Write(&buf, binary.BigEndian, uint32(len(bomPath.FileRefs)))
	}

	// Write to file
	_, err = file.Write(buf.Bytes())
	return err
}

