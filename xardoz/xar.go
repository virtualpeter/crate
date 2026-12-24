// SPDX-License-Identifier: MIT

// Package xardoz reads and writes XAR containers. The writer produces
// unsigned, flat archives for macOS Installer. The reader opens a XAR,
// including Apple .xip archives, and decodes zlib, bzip2 and stored members.
package xardoz

import (
	"bytes"
	"compress/zlib"
	"crypto/sha1"
	"encoding/binary"
	"errors"
	"fmt"
	"hash"
	"hash/adler32"
	"io"
	"math"
	"os"
	"path/filepath"
	"time"
)

// XAR's "application/x-gzip" member encoding is a zlib (RFC 1950) stream.
const (
	encodingGzip  = "application/x-gzip"
	encodingOctet = "application/octet-stream"
)

// The TOC is reserved before Payload is streamed, so its size must be fixed:
// the XML is padded to tocXMLSize and stored in one uncompressed zlib block.
const (
	headerSize = 28
	tocXMLSize = 4096
	tocSize    = 2 + 5 + tocXMLSize + 4 // zlib header, stored block header, data, Adler-32
	heapStart  = headerSize + tocSize
	payloadOff = sha1.Size // heap offset of Payload, after the TOC digest
)

// The 28-byte XAR v1 header is serialized in network byte order.
type header struct {
	Magic              [4]byte
	Size               uint16
	Version            uint16
	TOCLen             uint64
	UncompressedTOCLen uint64
	ChecksumAlgorithm  uint32
}

type member struct {
	name      string
	size      int64 // decoded bytes
	length    int64 // stored bytes in the heap
	encoding  string
	archived  string
	extracted string
}

// Writer streams a package to a private temporary file beside the output.
// Write supplies Payload, which must already be gzip-compressed; Finish
// then appends Bom and PackageInfo, which may depend on the payload pass,
// and atomically replaces the output. Payload is written once, directly into
// the package, so it is never staged or copied.
type Writer struct {
	path    string
	dir     string
	f       *os.File
	payload hash.Hash
	n       int64
	err     error
}

// NewWriter starts a package at outputPath. The output directory must exist;
// the output must be absent or a regular file. Call Finish or Abort.
func NewWriter(outputPath string) (*Writer, error) {
	if outputPath == "" {
		return nil, errors.New("xardoz: output path is required")
	}
	mode := os.FileMode(0666)
	if existing, err := os.Lstat(outputPath); err == nil {
		if !existing.Mode().IsRegular() {
			return nil, fmt.Errorf("%s: expected a regular output file", outputPath)
		}
		mode &= existing.Mode().Perm()
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	// A private directory keeps the unfinished file private while allowing
	// the normal creation umask, and puts it on the output's file system.
	dir, err := os.MkdirTemp(filepath.Dir(outputPath), ".xardoz-")
	if err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(dir, "package"), os.O_RDWR|os.O_CREATE|os.O_EXCL, mode)
	if err == nil {
		_, err = f.Seek(heapStart+payloadOff, io.SeekStart)
		if err != nil {
			f.Close()
		}
	}
	if err != nil {
		os.RemoveAll(dir)
		return nil, err
	}
	return &Writer{path: outputPath, dir: dir, f: f, payload: sha1.New()}, nil
}

// Write appends Payload bytes.
func (w *Writer) Write(p []byte) (int, error) {
	if w.err != nil {
		return 0, w.err
	}
	if w.f == nil {
		return 0, errors.New("xardoz: write after Finish or Abort")
	}
	n, err := w.f.Write(p)
	w.payload.Write(p[:n])
	w.n += int64(n)
	if err == nil && n != len(p) {
		err = io.ErrShortWrite
	}
	w.err = err
	return n, err
}

// Abort discards the unfinished package, leaving any existing output intact.
func (w *Writer) Abort() error {
	if w.f == nil {
		return nil
	}
	err := w.f.Close()
	w.f = nil
	return errors.Join(err, os.RemoveAll(w.dir))
}

// Finish compresses bom and packageInfo into the heap, writes the header and
// table of contents, syncs, and renames the package over the output. On
// failure the output is left intact. An optional scripts reader is stored
// uncompressed, like Payload, because Scripts is already a gzip stream.
func (w *Writer) Finish(bom, packageInfo io.Reader, scripts ...io.Reader) error {
	if w.f == nil {
		return errors.New("xardoz: Finish after Finish or Abort")
	}
	var script io.Reader
	if len(scripts) > 0 {
		script = scripts[0]
	}
	err := w.finish(bom, packageInfo, script)
	if err == nil {
		err = w.f.Sync()
	}
	closeErr := w.f.Close()
	w.f = nil
	if err = errors.Join(err, closeErr); err == nil {
		err = os.Rename(filepath.Join(w.dir, "package"), w.path)
	}
	return errors.Join(err, os.RemoveAll(w.dir))
}

func (w *Writer) finish(bom, packageInfo, scripts io.Reader) error {
	if w.err != nil {
		return w.err
	}
	if w.n == 0 {
		return errors.New("xardoz: Payload is empty")
	}
	digest := fmt.Sprintf("%x", w.payload.Sum(nil))
	files := []member{{name: "Payload", size: w.n, length: w.n, encoding: encodingOctet, archived: digest, extracted: digest}}
	if scripts != nil {
		stored, err := w.store("Scripts", scripts)
		if err != nil {
			return err
		}
		files = append(files, stored)
	}
	for _, m := range []struct {
		name string
		r    io.Reader
	}{{"Bom", bom}, {"PackageInfo", packageInfo}} {
		compressed, err := w.compress(m.name, m.r)
		if err != nil {
			return err
		}
		files = append(files, compressed)
	}
	var prefix bytes.Buffer
	if err := writeTOC(&prefix, files); err != nil {
		return err
	}
	_, err := w.f.WriteAt(prefix.Bytes(), 0)
	return err
}

type countWriter int64

func (c *countWriter) Write(p []byte) (int, error) {
	*c += countWriter(len(p))
	return len(p), nil
}

func (w *Writer) compress(name string, r io.Reader) (member, error) {
	archived, extracted := sha1.New(), sha1.New()
	var length, size countWriter
	z, err := zlib.NewWriterLevel(io.MultiWriter(w.f, archived, &length), zlib.BestCompression)
	if err != nil {
		return member{}, err
	}
	if _, err := io.Copy(io.MultiWriter(z, extracted, &size), r); err != nil {
		return member{}, fmt.Errorf("%s: %w", name, err)
	}
	if err := z.Close(); err != nil {
		return member{}, fmt.Errorf("%s: %w", name, err)
	}
	if size == 0 {
		return member{}, fmt.Errorf("xardoz: %s is empty", name)
	}
	return member{
		name: name, size: int64(size), length: int64(length), encoding: encodingGzip,
		archived: fmt.Sprintf("%x", archived.Sum(nil)), extracted: fmt.Sprintf("%x", extracted.Sum(nil)),
	}, nil
}

func (w *Writer) store(name string, r io.Reader) (member, error) {
	h := sha1.New()
	var n countWriter
	if _, err := io.Copy(io.MultiWriter(w.f, h, &n), r); err != nil {
		return member{}, fmt.Errorf("%s: %w", name, err)
	}
	if n == 0 {
		return member{}, fmt.Errorf("xardoz: %s is empty", name)
	}
	digest := fmt.Sprintf("%x", h.Sum(nil))
	return member{
		name: name, size: int64(n), length: int64(n), encoding: encodingOctet,
		archived: digest, extracted: digest,
	}, nil
}

// Create packages the nonempty regular files Bom, PackageInfo and Payload
// from inputDir, ignoring unrelated entries. Bom and PackageInfo are
// compressed in the XAR heap; Payload must already be a gzip stream and is
// stored without a second compression layer. On macOS and Linux the
// destination is replaced atomically after a successful write.
func Create(inputDir, outputPath string) (result error) {
	if inputDir == "" || outputPath == "" {
		return errors.New("xardoz: input directory and output path are required")
	}
	existing, err := os.Lstat(outputPath)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	readers := make(map[string]io.Reader)
	names := []string{"Bom", "PackageInfo", "Payload"}
	if _, err := os.Lstat(filepath.Join(inputDir, "Scripts")); err == nil {
		names = append(names, "Scripts")
	} else if !os.IsNotExist(err) {
		return err
	}
	for _, name := range names {
		path := filepath.Join(inputDir, name)
		info, err := os.Lstat(path)
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() || info.Size() <= 0 {
			return fmt.Errorf("%s: expected a nonempty regular file", path)
		}
		if existing != nil && os.SameFile(existing, info) {
			return fmt.Errorf("%s: output aliases an input member", path)
		}
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		defer func() {
			if err := f.Close(); err != nil {
				result = errors.Join(result, err)
			}
		}()
		opened, err := f.Stat()
		if err != nil {
			return err
		}
		if !os.SameFile(info, opened) {
			return fmt.Errorf("%s: file changed while opening", path)
		}
		readers[name] = &exactReader{r: f, left: info.Size(), name: name}
	}
	w, err := NewWriter(outputPath)
	if err != nil {
		return err
	}
	if _, err := io.Copy(w, readers["Payload"]); err != nil {
		return errors.Join(err, w.Abort())
	}
	if scripts, ok := readers["Scripts"]; ok {
		return w.Finish(readers["Bom"], readers["PackageInfo"], scripts)
	}
	return w.Finish(readers["Bom"], readers["PackageInfo"])
}

// exactReader fails unless r yields exactly left bytes, so a member that
// grows or shrinks while archiving is rejected.
type exactReader struct {
	r    io.Reader
	left int64
	name string
}

func (e *exactReader) Read(p []byte) (int, error) {
	if int64(len(p)) > e.left+1 {
		p = p[:e.left+1]
	}
	n, err := e.r.Read(p)
	e.left -= int64(n)
	switch {
	case e.left < 0:
		return n, fmt.Errorf("%s: size changed while archiving", e.name)
	case err == io.EOF && e.left > 0:
		return n, fmt.Errorf("%s: size changed while archiving", e.name)
	}
	return n, err
}

// writeTOC writes the header, the stored table of contents and its digest,
// laying out the heap in the order of files after the digest.
func writeTOC(out io.Writer, files []member) error {
	var raw bytes.Buffer
	raw.WriteString(`<?xml version="1.0" encoding="UTF-8"?><xar><toc>`)
	fmt.Fprintf(&raw, `<creation-time>%s</creation-time>`, time.Now().UTC().Format("2006-01-02T15:04:05"))
	raw.WriteString(`<checksum style="sha1"><offset>0</offset><size>20</size></checksum>`)
	// Only fixed member names, MIME constants, numeric fields and hex digests
	// enter the XML. Offsets are relative to the heap, starting after the TOC digest.
	offset := int64(sha1.Size)
	for i, m := range files {
		if m.length > math.MaxInt64-offset {
			return fmt.Errorf("%s: XAR heap too large", m.name)
		}
		fmt.Fprintf(&raw, `<file id="%d"><name>%s</name><type>file</type><mode>0644</mode>`, i+1, m.name)
		raw.WriteString(`<user>root</user><group>wheel</group><data>`)
		fmt.Fprintf(&raw, `<length>%d</length><offset>%d</offset><size>%d</size>`, m.length, offset, m.size)
		fmt.Fprintf(&raw, `<encoding style="%s"/>`, m.encoding)
		fmt.Fprintf(&raw, `<archived-checksum style="sha1">%s</archived-checksum>`, m.archived)
		fmt.Fprintf(&raw, `<extracted-checksum style="sha1">%s</extracted-checksum>`, m.extracted)
		raw.WriteString(`</data></file>`)
		offset += m.length
	}
	raw.WriteString(`</toc>`)
	const end = `</xar>`
	if raw.Len()+len(end) > tocXMLSize {
		return errors.New("xardoz: table of contents too large")
	}
	raw.Write(bytes.Repeat([]byte(" "), tocXMLSize-raw.Len()-len(end)))
	raw.WriteString(end)

	// One final stored deflate block: BFINAL=1, BTYPE=00, LEN and ~LEN.
	stored := make([]byte, 0, tocSize)
	stored = append(stored, 0x78, 0x01, 0x01)
	stored = binary.LittleEndian.AppendUint16(stored, tocXMLSize)
	stored = binary.LittleEndian.AppendUint16(stored, ^uint16(tocXMLSize))
	stored = append(stored, raw.Bytes()...)
	stored = binary.BigEndian.AppendUint32(stored, adler32.Checksum(raw.Bytes()))

	h := header{
		Magic: [4]byte{'x', 'a', 'r', '!'}, Size: headerSize, Version: 1,
		TOCLen: tocSize, UncompressedTOCLen: tocXMLSize,
		ChecksumAlgorithm: 1, // XAR_CKSUM_SHA1
	}
	var prefix bytes.Buffer
	if err := binary.Write(&prefix, binary.BigEndian, h); err != nil {
		return err
	}
	digest := sha1.Sum(stored)
	prefix.Write(stored)
	prefix.Write(digest[:])
	_, err := prefix.WriteTo(out)
	return err
}
