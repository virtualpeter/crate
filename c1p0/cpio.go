package c1p0

import (
	"archive/tar"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// Writer writes files in CPIO "newc" format (used by macOS)
type Writer struct {
	w                io.Writer
	fileBytesWritten int64 // Track bytes written for current file
}

// NewWriter creates a new CPIO writer
func NewWriter(w io.Writer) *Writer {
	return &Writer{
		w: w,
	}
}

// WriteHeader writes a CPIO header for a file or directory
func (cw *Writer) WriteHeader(hdr *tar.Header) error {
	return cw.WriteHeaderWithStat(hdr, nil)
}

// WriteHeaderWithStat writes a CPIO header with file system stat information
// This allows using actual inode, UID, GID, and device numbers for better compatibility
func (cw *Writer) WriteHeaderWithStat(hdr *tar.Header, stat *syscall.Stat_t) error {
	// CPIO "newc" format header structure
	// Each field is 8-byte ASCII hex-encoded

	name := hdr.Name
	// Ensure path uses forward slashes
	name = filepath.ToSlash(name)
	// Add null terminator
	nameBytes := []byte(name + "\x00")

	// Calculate sizes
	inode := uint32(1) // Default inode
	uid := uint32(0)   // Default to root
	gid := uint32(0)   // Default to wheel
	devmajor := uint32(0)
	devminor := uint32(0)
	
	// Use actual file metadata if provided
	if stat != nil {
		inode = uint32(stat.Ino)
		uid = uint32(stat.Uid)
		gid = uint32(stat.Gid)
		// Extract major/minor device numbers
		devmajor = uint32((stat.Dev >> 24) & 0xff)
		devminor = uint32(stat.Dev & 0xffffff)
	}
	
	mode := uint32(hdr.Mode & 07777)
	
	// Special case: TRAILER!!! should have mode 0 (no file type bits)
	if hdr.Name == "TRAILER!!!" {
		mode = 0 // TRAILER has no file type bits
	} else if hdr.Typeflag == tar.TypeDir {
		mode |= 040000 // Directory bit
	} else if hdr.Typeflag == tar.TypeSymlink {
		mode |= 0120000 // Symlink bit
	} else {
		mode |= 0100000 // Regular file bit
	}

	nlink := uint32(1)
	if stat != nil {
		nlink = uint32(stat.Nlink)
	}
	mtime := uint32(hdr.ModTime.Unix())
	size := uint32(0)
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

	// Write header directly to underlying writer without buffering
	// macOS Installer may expect CPIO data to be written without buffering
	// Write header fields (all 8-byte hex-encoded)
	if _, err := fmt.Fprintf(cw.w, "070701"); err != nil { // magic (CPIO newc format)
		return err
	}
	if _, err := fmt.Fprintf(cw.w, "%08x", inode); err != nil {
		return err
	}
	if _, err := fmt.Fprintf(cw.w, "%08x", mode); err != nil {
		return err
	}
	if _, err := fmt.Fprintf(cw.w, "%08x", uid); err != nil {
		return err
	}
	if _, err := fmt.Fprintf(cw.w, "%08x", gid); err != nil {
		return err
	}
	if _, err := fmt.Fprintf(cw.w, "%08x", nlink); err != nil {
		return err
	}
	if _, err := fmt.Fprintf(cw.w, "%08x", mtime); err != nil {
		return err
	}
	if _, err := fmt.Fprintf(cw.w, "%08x", size); err != nil {
		return err
	}
	if _, err := fmt.Fprintf(cw.w, "%08x", devmajor); err != nil {
		return err
	}
	if _, err := fmt.Fprintf(cw.w, "%08x", devminor); err != nil {
		return err
	}
	if _, err := fmt.Fprintf(cw.w, "%08x", rdevmajor); err != nil {
		return err
	}
	if _, err := fmt.Fprintf(cw.w, "%08x", rdevminor); err != nil {
		return err
	}
	if _, err := fmt.Fprintf(cw.w, "%08x", namesize); err != nil {
		return err
	}
	if _, err := fmt.Fprintf(cw.w, "%08x", check); err != nil {
		return err
	}

	// Write name
	if _, err := cw.w.Write(nameBytes); err != nil {
		return err
	}

	// Write padding
	if padding > 0 {
		if _, err := cw.w.Write(make([]byte, padding)); err != nil {
			return err
		}
	}

	// Store link target if symlink
	if hdr.Typeflag == tar.TypeSymlink {
		linkBytes := []byte(hdr.Linkname + "\x00")
		linkPadding := (4 - (len(linkBytes) % 4)) % 4
		cw.w.Write(linkBytes)
		cw.w.Write(make([]byte, linkPadding))
	}

	// Reset file bytes counter for new file
	cw.fileBytesWritten = 0

	return nil
}

// Write writes file data (must be called after WriteHeader for files)
// Note: CPIO file data should be padded to 4-byte boundary at the END of the file,
// not after each write. We'll handle padding when the file is complete.
func (cw *Writer) Write(b []byte) (int, error) {
	n, err := cw.w.Write(b)
	if err != nil {
		return n, err
	}
	cw.fileBytesWritten += int64(n)
	return n, nil
}

// padFileData pads the current file's data to a 4-byte boundary
// This should be called after all file data has been written
func (cw *Writer) padFileData() error {
	padding := (4 - (int(cw.fileBytesWritten) % 4)) % 4
	if padding > 0 {
		_, err := cw.w.Write(make([]byte, padding))
		return err
	}
	return nil
}

// Close finishes the CPIO archive by writing the trailer
func (cw *Writer) Close() error {
	// Write CPIO trailer (file named "TRAILER!!!")
	// The TRAILER should have mode 0 (no file type bits set), not regular file mode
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

// CreateArchive creates a CPIO archive from a directory
func CreateArchive(inputDir string, w io.Writer) error {
	cw := NewWriter(w)
	defer cw.Close()

	// Write "." directory entry first (required for macOS packages)
	rootDir := &tar.Header{
		Name:     ".",
		Typeflag: tar.TypeDir,
		Size:     0,
		Mode:     0755,
		ModTime:  time.Now(),
	}
	if err := cw.WriteHeader(rootDir); err != nil {
		return fmt.Errorf("failed to write root directory entry: %w", err)
	}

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
		// macOS cpio prefixes paths with "./" (except the root ".")
		pathForArchive := filepath.ToSlash(relPath)
		if !strings.HasPrefix(pathForArchive, "./") {
			pathForArchive = "./" + pathForArchive
		}

		hdr := &tar.Header{
			Name:    pathForArchive,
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

		// Get file stat for actual metadata (inode, UID, GID, device numbers)
		var stat *syscall.Stat_t
		if sysStat := info.Sys(); sysStat != nil {
			if s, ok := sysStat.(*syscall.Stat_t); ok {
				stat = s
			}
		}
		
		if err := cw.WriteHeaderWithStat(hdr, stat); err != nil {
			return fmt.Errorf("failed to write cpio header for %s: %w", path, err)
		}

		if hdr.Typeflag == tar.TypeReg && hdr.Size > 0 {
			file, err := os.Open(path)
			if err != nil {
				return fmt.Errorf("failed to open file %s: %w", path, err)
			}

			buf := make([]byte, 32*1024) // 32KB buffer
			copied, err := io.CopyBuffer(cw, file, buf)
			file.Close()
			if err != nil {
				return fmt.Errorf("failed to copy file content %s: %w", path, err)
			}

			// Verify we copied the expected amount
			if copied != hdr.Size {
				return fmt.Errorf("file size mismatch for %s: header says %d but copied %d bytes", path, hdr.Size, copied)
			}

			// Pad file data to 4-byte boundary
			if err := cw.padFileData(); err != nil {
				return fmt.Errorf("failed to pad file data for %s: %w", path, err)
			}
		} else if hdr.Typeflag == tar.TypeDir {
			// Directories don't have file data, but ensure padding is reset
			cw.fileBytesWritten = 0
		}

		return nil
	})
}

