package pkg

import (
	"archive/tar"
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"
)

// cpioWriter writes files in CPIO "newc" format (used by macOS)
type cpioWriter struct {
	w   io.Writer
	buf *bytes.Buffer
}

// newCPIOWriter creates a new CPIO writer
func newCPIOWriter(w io.Writer) *cpioWriter {
	return &cpioWriter{
		w:   w,
		buf: bytes.NewBuffer(nil),
	}
}

// WriteHeader writes a CPIO header for a file or directory
func (cw *cpioWriter) WriteHeader(hdr *tar.Header) error {
	// CPIO "newc" format header structure
	// Each field is 8-byte ASCII hex-encoded

	name := hdr.Name
	// Ensure path uses forward slashes
	name = filepath.ToSlash(name)
	// Add null terminator
	nameBytes := []byte(name + "\x00")

	// Calculate sizes
	inode := uint32(1) // Simple inode assignment
	mode := uint32(hdr.Mode & 07777)
	if hdr.Typeflag == tar.TypeDir {
		mode |= 040000 // Directory bit
	} else if hdr.Typeflag == tar.TypeSymlink {
		mode |= 0120000 // Symlink bit
	} else {
		mode |= 0100000 // Regular file bit
	}

	uid := uint32(0) // root
	gid := uint32(0) // wheel
	nlink := uint32(1)
	mtime := uint32(hdr.ModTime.Unix())
	size := uint32(0)
	devmajor := uint32(0)
	devminor := uint32(0)
	rdevmajor := uint32(0)
	rdevminor := uint32(0)
	namesize := uint32(len(nameBytes))
	check := uint32(0)

	if hdr.Typeflag != tar.TypeDir && hdr.Typeflag != tar.TypeSymlink {
		size = uint32(hdr.Size)
	}

	// Calculate header + name padding to 4-byte boundary
	headerSize := 110 // Fixed header size
	totalHeaderSize := headerSize + len(nameBytes)
	padding := (4 - (totalHeaderSize % 4)) % 4

	// Write header fields (all 8-byte hex-encoded)
	fmt.Fprintf(cw.buf, "070701") // magic (CPIO newc format)
	fmt.Fprintf(cw.buf, "%08x", inode)
	fmt.Fprintf(cw.buf, "%08x", mode)
	fmt.Fprintf(cw.buf, "%08x", uid)
	fmt.Fprintf(cw.buf, "%08x", gid)
	fmt.Fprintf(cw.buf, "%08x", nlink)
	fmt.Fprintf(cw.buf, "%08x", mtime)
	fmt.Fprintf(cw.buf, "%08x", size)
	fmt.Fprintf(cw.buf, "%08x", devmajor)
	fmt.Fprintf(cw.buf, "%08x", devminor)
	fmt.Fprintf(cw.buf, "%08x", rdevmajor)
	fmt.Fprintf(cw.buf, "%08x", rdevminor)
	fmt.Fprintf(cw.buf, "%08x", namesize)
	fmt.Fprintf(cw.buf, "%08x", check)

	// Write name
	cw.buf.Write(nameBytes)

	// Write padding
	cw.buf.Write(make([]byte, padding))

	// Write to underlying writer
	if _, err := cw.w.Write(cw.buf.Bytes()); err != nil {
		return err
	}
	cw.buf.Reset()

	// Store link target if symlink
	if hdr.Typeflag == tar.TypeSymlink {
		linkBytes := []byte(hdr.Linkname + "\x00")
		linkPadding := (4 - (len(linkBytes) % 4)) % 4
		cw.w.Write(linkBytes)
		cw.w.Write(make([]byte, linkPadding))
	}

	return nil
}

// Write writes file data (must be called after WriteHeader for files)
func (cw *cpioWriter) Write(b []byte) (int, error) {
	n, err := cw.w.Write(b)
	// Pad to 4-byte boundary
	padding := (4 - (len(b) % 4)) % 4
	if padding > 0 {
		cw.w.Write(make([]byte, padding))
	}
	return n, err
}

// Close finishes the CPIO archive by writing the trailer
func (cw *cpioWriter) Close() error {
	// Write CPIO trailer (file named "TRAILER!!!")
	trailer := &tar.Header{
		Name:     "TRAILER!!!",
		Typeflag: tar.TypeReg,
		Size:     0,
		Mode:     0,
		ModTime:  time.Now(),
	}

	if err := cw.WriteHeader(trailer); err != nil {
		return err
	}

	return nil
}

// CreateCPIOArchive creates a CPIO archive from a directory
func CreateCPIOArchive(inputDir string, w io.Writer) error {
	cw := newCPIOWriter(w)
	defer cw.Close()

	return filepath.Walk(inputDir, func(path string, info os.FileInfo, err error) error {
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

		// Create tar-like header
		hdr := &tar.Header{
			Name:    filepath.ToSlash(relPath),
			ModTime: info.ModTime(),
			Mode:    int64(info.Mode().Perm()),
		}

		if info.IsDir() {
			hdr.Typeflag = tar.TypeDir
			hdr.Size = 0
		} else if info.Mode()&os.ModeSymlink != 0 {
			hdr.Typeflag = tar.TypeSymlink
			hdr.Linkname, _ = os.Readlink(path)
			hdr.Size = 0
		} else {
			hdr.Typeflag = tar.TypeReg
			hdr.Size = info.Size()
		}

		if err := cw.WriteHeader(hdr); err != nil {
			return fmt.Errorf("failed to write cpio header for %s: %w", path, err)
		}

		if hdr.Typeflag == tar.TypeReg && hdr.Size > 0 {
			file, err := os.Open(path)
			if err != nil {
				return fmt.Errorf("failed to open file %s: %w", path, err)
			}

			buf := make([]byte, 32*1024) // 32KB buffer
			if _, err := io.CopyBuffer(cw, file, buf); err != nil {
				file.Close()
				return fmt.Errorf("failed to copy file content %s: %w", path, err)
			}
			file.Close()
		}

		return nil
	})
}

