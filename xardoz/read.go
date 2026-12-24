package xardoz

import (
	"bytes"
	"compress/bzip2"
	"compress/zlib"
	"crypto/sha1"
	"encoding/binary"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"hash"
	"io"
	"os"
	"path"
	"strings"
)

const (
	encodingBzip2 = "application/x-bzip2"
	encodingBzip  = "application/x-bzip"
)

// File is one XAR member. Offset is relative to the start of the heap.
type File struct {
	Name              string
	Type              string
	Size              int64
	Length            int64
	Offset            int64
	Encoding          string
	ArchivedChecksum  string
	ExtractedChecksum string
	ArchivedStyle     string
	ExtractedStyle    string
}

// Archive is an opened XAR container.
type Archive struct {
	r     io.ReaderAt
	c     io.Closer
	heap  int64
	files []File
	by    map[string]int
}

type tocXML struct {
	Checksum struct {
		Style  string `xml:"style,attr"`
		Offset int64  `xml:"offset"`
		Size   int64  `xml:"size"`
	} `xml:"checksum"`
	Files []tocFile `xml:"file"`
}

type tocFile struct {
	Name string    `xml:"name"`
	Type string    `xml:"type"`
	Data *tocData  `xml:"data"`
	File []tocFile `xml:"file"`
}

type tocData struct {
	Length   int64 `xml:"length"`
	Offset   int64 `xml:"offset"`
	Size     int64 `xml:"size"`
	Encoding struct {
		Style string `xml:"style,attr"`
	} `xml:"encoding"`
	Archived struct {
		Style string `xml:"style,attr"`
		Value string `xml:",chardata"`
	} `xml:"archived-checksum"`
	Extracted struct {
		Style string `xml:"style,attr"`
		Value string `xml:",chardata"`
	} `xml:"extracted-checksum"`
}

// Open reads the XAR header and table of contents. Member checksums are
// checked when a file is fully read.
func Open(name string) (*Archive, error) {
	f, err := os.Open(name)
	if err != nil {
		return nil, err
	}
	a, err := openReaderAt(f, f)
	if err != nil {
		f.Close()
		return nil, err
	}
	return a, nil
}

// OpenReaderAt reads a XAR from r. Close is a no-op; the caller keeps r.
func OpenReaderAt(r io.ReaderAt) (*Archive, error) {
	if r == nil {
		return nil, errors.New("xardoz: nil reader")
	}
	return openReaderAt(r, nil)
}

func openReaderAt(r io.ReaderAt, c io.Closer) (*Archive, error) {
	var hdr [headerSize]byte
	if err := readAt(r, 0, hdr[:]); err != nil {
		return nil, fmt.Errorf("xardoz: header: %w", err)
	}
	if string(hdr[:4]) != "xar!" {
		return nil, errors.New("xardoz: bad magic")
	}
	size := binary.BigEndian.Uint16(hdr[4:6])
	version := binary.BigEndian.Uint16(hdr[6:8])
	tocLen := binary.BigEndian.Uint64(hdr[8:16])
	tocUnc := binary.BigEndian.Uint64(hdr[16:24])
	cksum := binary.BigEndian.Uint32(hdr[24:28])
	if size < headerSize || version != 1 {
		return nil, fmt.Errorf("xardoz: unsupported header size %d version %d", size, version)
	}
	if tocLen == 0 || tocUnc == 0 || tocLen > 64<<20 || tocUnc > 64<<20 {
		return nil, errors.New("xardoz: table of contents is missing or too large")
	}
	compressed := make([]byte, tocLen)
	if err := readAt(r, int64(size), compressed); err != nil {
		return nil, fmt.Errorf("xardoz: truncated table of contents: %w", err)
	}
	zr, err := zlib.NewReader(bytes.NewReader(compressed))
	if err != nil {
		return nil, fmt.Errorf("xardoz: table of contents: %w", err)
	}
	raw, err := io.ReadAll(io.LimitReader(zr, int64(tocUnc)+1))
	closeErr := zr.Close()
	if err != nil {
		return nil, fmt.Errorf("xardoz: table of contents: %w", err)
	}
	if closeErr != nil {
		return nil, fmt.Errorf("xardoz: table of contents: %w", closeErr)
	}
	if uint64(len(raw)) != tocUnc {
		return nil, fmt.Errorf("xardoz: table of contents decoded %d bytes, header says %d", len(raw), tocUnc)
	}
	heap := int64(size) + int64(tocLen)
	var doc struct {
		TOC tocXML `xml:"toc"`
	}
	if err := xml.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("xardoz: table of contents XML: %w", err)
	}
	toc := doc.TOC
	if cksum != 0 {
		if err := checkTOC(r, heap, compressed, cksum, toc); err != nil {
			return nil, err
		}
	}
	a := &Archive{r: r, c: c, heap: heap, by: map[string]int{}}
	if err := a.addFiles("", toc.Files); err != nil {
		return nil, err
	}
	return a, nil
}

func readAt(r io.ReaderAt, off int64, buf []byte) error {
	_, err := io.ReadFull(io.NewSectionReader(r, off, int64(len(buf))), buf)
	return err
}

func checkTOC(r io.ReaderAt, heap int64, compressed []byte, alg uint32, toc tocXML) error {
	if toc.Checksum.Size <= 0 || toc.Checksum.Size > 64 {
		return errors.New("xardoz: missing table of contents checksum")
	}
	sum := make([]byte, toc.Checksum.Size)
	if err := readAt(r, heap+toc.Checksum.Offset, sum); err != nil {
		return fmt.Errorf("xardoz: table of contents checksum: %w", err)
	}
	var got []byte
	switch alg {
	case 1:
		d := sha1.Sum(compressed)
		got = d[:]
	default:
		return fmt.Errorf("xardoz: unsupported checksum algorithm %d", alg)
	}
	style := strings.ToLower(toc.Checksum.Style)
	if style != "" && style != "sha1" {
		return fmt.Errorf("xardoz: unsupported checksum style %q", toc.Checksum.Style)
	}
	if !bytes.Equal(sum, got) {
		return errors.New("xardoz: table of contents checksum mismatch")
	}
	return nil
}

func (a *Archive) addFiles(prefix string, files []tocFile) error {
	for _, tf := range files {
		name := tf.Name
		if prefix != "" {
			name = path.Join(prefix, tf.Name)
		}
		if name == "" {
			return errors.New("xardoz: member with an empty name")
		}
		if tf.Data != nil {
			enc := tf.Data.Encoding.Style
			if enc == "" {
				enc = encodingOctet
			}
			file := File{
				Name: name, Type: tf.Type, Size: tf.Data.Size, Length: tf.Data.Length,
				Offset: tf.Data.Offset, Encoding: enc,
				ArchivedChecksum:  strings.TrimSpace(tf.Data.Archived.Value),
				ExtractedChecksum: strings.TrimSpace(tf.Data.Extracted.Value),
				ArchivedStyle:     tf.Data.Archived.Style, ExtractedStyle: tf.Data.Extracted.Style,
			}
			if file.Length < 0 || file.Size < 0 || file.Offset < 0 {
				return fmt.Errorf("xardoz: %s: negative size or offset", name)
			}
			if _, ok := a.by[name]; ok {
				return fmt.Errorf("xardoz: duplicate member %s", name)
			}
			a.by[name] = len(a.files)
			a.files = append(a.files, file)
		}
		if err := a.addFiles(name, tf.File); err != nil {
			return err
		}
	}
	return nil
}

// Close releases the archive file. Archives opened with OpenReaderAt
// have no file to close.
func (a *Archive) Close() error {
	if a == nil || a.c == nil {
		return nil
	}
	err := a.c.Close()
	a.c = nil
	a.r = nil
	return err
}

// Files returns the archive members in table-of-contents order.
func (a *Archive) Files() []File {
	out := make([]File, len(a.files))
	copy(out, a.files)
	return out
}

// Lookup returns a member by slash-separated name.
func (a *Archive) Lookup(name string) (File, bool) {
	i, ok := a.by[name]
	if !ok {
		return File{}, false
	}
	return a.files[i], true
}

// ReadFile decodes a member and checks its SHA-1 checksums.
func (a *Archive) ReadFile(name string) ([]byte, error) {
	r, err := a.Open(name)
	if err != nil {
		return nil, err
	}
	data, err := io.ReadAll(r)
	return data, errors.Join(err, r.Close())
}

// Open returns a decoded reader for a member. Close checks the extracted
// size and SHA-1 checksums when the stream was fully consumed.
func (a *Archive) Open(name string) (io.ReadCloser, error) {
	file, ok := a.Lookup(name)
	if !ok {
		return nil, fmt.Errorf("xardoz: %s not found", name)
	}
	stored := io.NewSectionReader(a.r, a.heap+file.Offset, file.Length)
	return newMemberReader(file, stored)
}

// StoredReaderAt returns a ReaderAt over a member's stored bytes. The
// member must be stored without extra encoding.
func (a *Archive) StoredReaderAt(name string) (io.ReaderAt, int64, error) {
	file, ok := a.Lookup(name)
	if !ok {
		return nil, 0, fmt.Errorf("xardoz: %s not found", name)
	}
	if file.Encoding != encodingOctet {
		return nil, 0, fmt.Errorf("xardoz: %s is encoded as %s", name, file.Encoding)
	}
	return io.NewSectionReader(a.r, a.heap+file.Offset, file.Length), file.Length, nil
}

type memberReader struct {
	file      File
	src       io.Reader
	decoded   io.Reader
	closer    io.Closer
	archived  hash.Hash
	extracted hash.Hash
	nstore    int64
	nout      int64
	eof       bool
}

func newMemberReader(file File, stored io.Reader) (*memberReader, error) {
	m := &memberReader{file: file, archived: sha1.New(), extracted: sha1.New()}
	hashed := io.TeeReader(stored, m.archived)
	m.src = hashed
	switch file.Encoding {
	case encodingOctet:
		m.decoded = hashed
	case encodingGzip:
		zr, err := zlib.NewReader(hashed)
		if err != nil {
			return nil, fmt.Errorf("xardoz: %s: %w", file.Name, err)
		}
		m.decoded, m.closer = zr, zr
	case encodingBzip2, encodingBzip:
		m.decoded = bzip2.NewReader(hashed)
	default:
		return nil, fmt.Errorf("xardoz: %s: unsupported encoding %s", file.Name, file.Encoding)
	}
	return m, nil
}

func (m *memberReader) Read(p []byte) (int, error) {
	n, err := m.decoded.Read(p)
	if n > 0 {
		m.extracted.Write(p[:n])
		m.nout += int64(n)
	}
	if err == io.EOF {
		m.eof = true
	}
	return n, err
}

func (m *memberReader) Close() error {
	var err error
	if m.closer != nil {
		err = m.closer.Close()
	}
	if !m.eof {
		return err
	}
	if m.nout != m.file.Size {
		err = errors.Join(err, fmt.Errorf("xardoz: %s: decoded %d bytes, want %d", m.file.Name, m.nout, m.file.Size))
	}
	if sumErr := checkDigest(m.file.Name, "extracted", m.file.ExtractedStyle, m.file.ExtractedChecksum, m.extracted); sumErr != nil {
		err = errors.Join(err, sumErr)
	}
	if m.file.Encoding == encodingOctet {
		if sumErr := checkDigest(m.file.Name, "archived", m.file.ArchivedStyle, m.file.ArchivedChecksum, m.archived); sumErr != nil {
			err = errors.Join(err, sumErr)
		}
	} else if m.file.ArchivedChecksum != "" {
		// Drain any unread stored bytes so the archived digest covers Length.
		if _, copyErr := io.Copy(io.Discard, m.src); copyErr != nil {
			err = errors.Join(err, copyErr)
		}
		if sumErr := checkDigest(m.file.Name, "archived", m.file.ArchivedStyle, m.file.ArchivedChecksum, m.archived); sumErr != nil {
			err = errors.Join(err, sumErr)
		}
	}
	return err
}

func checkDigest(name, kind, style, want string, h hash.Hash) error {
	if want == "" {
		return nil
	}
	style = strings.ToLower(style)
	if style != "" && style != "sha1" {
		return fmt.Errorf("xardoz: %s: unsupported %s checksum %q", name, kind, style)
	}
	got := hex.EncodeToString(h.Sum(nil))
	if !strings.EqualFold(got, want) {
		return fmt.Errorf("xardoz: %s: %s checksum mismatch", name, kind)
	}
	return nil
}
