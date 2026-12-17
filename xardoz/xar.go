package xardoz

import (
	"bytes"
	"compress/zlib"
	"crypto/sha1"
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Header represents the XAR file header
type Header struct {
	Magic              [4]byte
	Size               uint16
	Version            uint16
	TOCLen             uint64
	UncompressedTOCLen uint64
	ChecksumAlgorithm  uint32
}

// File represents a file entry in the XAR TOC
type File struct {
	Name  string
	Type  string
	Mode  string
	User  string
	Group string
	Data  FileData
}

// FileData represents file data information
type FileData struct {
	Length            uint64
	Offset            uint64
	Size              uint64
	Encoding          string
	ArchivedChecksum  string // SHA1 of compressed data
	ExtractedChecksum string // SHA1 of uncompressed data
}

// Create writes the three staged package members verbatim. Payload already
// contains a gzip stream; Installer must not need to undo XAR compression.
func Create(inputDir, outputPath string) error {
	// All offsets are relative to the heap following the compressed TOC.
	// Its first entry is the digest of that TOC, not part of the header.
	offset := uint64(sha1.Size)
	var files []File
	var inputs []*io.SectionReader
	for _, name := range []string{"Bom", "PackageInfo", "Payload"} {
		f, err := os.Open(filepath.Join(inputDir, name))
		if err != nil {
			return err
		}
		defer f.Close()
		info, err := f.Stat()
		if err != nil {
			return err
		}
		h := sha1.New()
		n, err := io.Copy(h, f)
		if err != nil {
			return err
		}
		hash := fmt.Sprintf("%x", h.Sum(nil))
		files = append(files, File{
			Name: name, Type: "file", Mode: fmt.Sprintf("%04o", info.Mode().Perm()),
			User: "root", Group: "wheel",
			Data: FileData{
				Offset: offset, Length: uint64(n), Size: uint64(n),
				Encoding: "application/octet-stream", ArchivedChecksum: hash, ExtractedChecksum: hash,
			},
		})
		inputs = append(inputs, io.NewSectionReader(f, 0, n))
		offset += uint64(n)
	}

	tocXML := buildTOCXML(files)
	var tocBuf bytes.Buffer
	zlibWriter := zlib.NewWriter(&tocBuf)
	if _, err := zlibWriter.Write([]byte(tocXML)); err != nil {
		return fmt.Errorf("failed to compress TOC: %w", err)
	}
	if err := zlibWriter.Close(); err != nil {
		return fmt.Errorf("failed to close zlib writer: %w", err)
	}
	compressedTOC := tocBuf.Bytes()
	digest := sha1.Sum(compressedTOC)
	header := Header{
		Magic: [4]byte{'x', 'a', 'r', '!'}, Size: 28, Version: 1,
		TOCLen: uint64(len(compressedTOC)), UncompressedTOCLen: uint64(len(tocXML)),
		ChecksumAlgorithm: 1, // XAR_CKSUM_SHA1
	}

	out, err := os.Create(outputPath)
	if err != nil {
		return err
	}
	defer out.Close()
	if err := binary.Write(out, binary.BigEndian, header); err != nil {
		return err
	}
	if _, err := out.Write(compressedTOC); err != nil {
		return err
	}
	if _, err := out.Write(digest[:]); err != nil {
		return err
	}
	for i, input := range inputs {
		if _, err := io.CopyN(out, input, input.Size()); err != nil {
			return fmt.Errorf("write %s: %w", files[i].Name, err)
		}
	}
	return out.Close()
}

func buildTOCXML(files []File) string {
	var builder strings.Builder
	builder.WriteString(`<?xml version="1.0" encoding="UTF-8"?>`)
	builder.WriteString(`<xar>`)
	builder.WriteString(`<toc>`)
	builder.WriteString(fmt.Sprintf(`<creation-time>%s</creation-time>`, time.Now().UTC().Format("2006-01-02T15:04:05")))
	// The checksum starts at heap offset zero.
	builder.WriteString(`<checksum style="sha1"><offset>0</offset><size>20</size></checksum>`)

	// Files are listed in reverse order (highest id first)
	// Add id attributes starting from len(files) down to 1
	fileID := len(files)
	for _, file := range files {
		builder.WriteString(fmt.Sprintf(`<file id="%d">`, fileID))
		fileID--
		builder.WriteString(fmt.Sprintf(`<name>%s</name>`, escapeXML(file.Name)))
		if file.Type != "" {
			builder.WriteString(fmt.Sprintf(`<type>%s</type>`, escapeXML(file.Type)))
		}
		if file.Mode != "" {
			builder.WriteString(fmt.Sprintf(`<mode>%s</mode>`, escapeXML(file.Mode)))
		}
		if file.User != "" {
			builder.WriteString(fmt.Sprintf(`<user>%s</user>`, escapeXML(file.User)))
		}
		if file.Group != "" {
			builder.WriteString(fmt.Sprintf(`<group>%s</group>`, escapeXML(file.Group)))
		}
		if file.Data.Size > 0 {
			builder.WriteString(`<data>`)
			builder.WriteString(fmt.Sprintf(`<length>%d</length>`, file.Data.Length))
			builder.WriteString(fmt.Sprintf(`<offset>%d</offset>`, file.Data.Offset))
			builder.WriteString(fmt.Sprintf(`<size>%d</size>`, file.Data.Size))
			if file.Data.Encoding != "" {
				builder.WriteString(fmt.Sprintf(`<encoding style="%s"/>`, file.Data.Encoding))
			}
			// Add checksum elements (required by macOS tools)
			if file.Data.ArchivedChecksum != "" {
				builder.WriteString(fmt.Sprintf(`<archived-checksum style="sha1">%s</archived-checksum>`, file.Data.ArchivedChecksum))
			}
			if file.Data.ExtractedChecksum != "" {
				builder.WriteString(fmt.Sprintf(`<extracted-checksum style="sha1">%s</extracted-checksum>`, file.Data.ExtractedChecksum))
			}
			builder.WriteString(`</data>`)
		}
		builder.WriteString(`</file>`)
	}

	builder.WriteString(`</toc>`)
	builder.WriteString(`</xar>`)
	return builder.String()
}

func escapeXML(s string) string {
	s = strings.ReplaceAll(s, "&", "&amp;")
	s = strings.ReplaceAll(s, "<", "&lt;")
	s = strings.ReplaceAll(s, ">", "&gt;")
	s = strings.ReplaceAll(s, "\"", "&quot;")
	s = strings.ReplaceAll(s, "'", "&apos;")
	return s
}
