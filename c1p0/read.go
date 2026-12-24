package c1p0

import (
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"syscall"
)

const headerSize = 76

// Header is one odc member. Size is the body length that follows the name.
type Header struct {
	Name  string
	Mode  uint32
	UID   uint32
	GID   uint32
	NLink uint32
	MTime int64
	Size  int64
	Dev   uint64
	Ino   uint64
}

// Reader parses a portable ASCII cpio stream.
type Reader struct {
	r      io.Reader
	off    int64
	body   int64
	remain int64
	header Header
	err    error
	done   bool
}

// NewReader returns an odc parser over r.
func NewReader(r io.Reader) *Reader {
	return &Reader{r: r}
}

// Offset is the number of bytes consumed from the stream.
func (r *Reader) Offset() int64 { return r.off }

// Next advances to the next member. The previous member's unread body is
// discarded. io.EOF is returned after TRAILER!!!.
func (r *Reader) Next() (Header, error) {
	if r.err != nil {
		return Header{}, r.err
	}
	if r.done {
		return Header{}, io.EOF
	}
	if err := r.skipBody(); err != nil {
		r.err = err
		return Header{}, err
	}
	var hdr [headerSize]byte
	if _, err := io.ReadFull(r.r, hdr[:]); err != nil {
		r.err = fmt.Errorf("c1p0: truncated header: %w", err)
		return Header{}, r.err
	}
	r.off += headerSize
	if string(hdr[:6]) != "070707" {
		r.err = fmt.Errorf("c1p0: bad magic %q", hdr[:6])
		return Header{}, r.err
	}
	dev, err1 := parseOctal(hdr[6:12])
	ino, err2 := parseOctal(hdr[12:18])
	mode, err3 := parseOctal(hdr[18:24])
	uid, err4 := parseOctal(hdr[24:30])
	gid, err5 := parseOctal(hdr[30:36])
	nlink, err6 := parseOctal(hdr[36:42])
	mtime, err7 := parseOctal(hdr[48:59])
	namesize, err8 := parseOctal(hdr[59:65])
	filesize, err9 := parseOctal(hdr[65:76])
	if err := firstErr(err1, err2, err3, err4, err5, err6, err7, err8, err9); err != nil {
		r.err = err
		return Header{}, err
	}
	if namesize == 0 || namesize > 256<<10 {
		r.err = fmt.Errorf("c1p0: bad name size %d", namesize)
		return Header{}, r.err
	}
	nameBuf := make([]byte, namesize)
	if _, err := io.ReadFull(r.r, nameBuf); err != nil {
		r.err = fmt.Errorf("c1p0: truncated name: %w", err)
		return Header{}, r.err
	}
	r.off += int64(namesize)
	if nameBuf[len(nameBuf)-1] != 0 {
		r.err = errors.New("c1p0: name is not NUL-terminated")
		return Header{}, r.err
	}
	name := string(nameBuf[:len(nameBuf)-1])
	if strings.ContainsRune(name, 0) {
		r.err = errors.New("c1p0: name contains NUL")
		return Header{}, r.err
	}
	h := Header{
		Name: name, Mode: uint32(mode), UID: uint32(uid), GID: uint32(gid),
		NLink: uint32(nlink), MTime: int64(mtime), Size: int64(filesize),
		Dev: dev, Ino: ino,
	}
	if name == "TRAILER!!!" {
		r.done = true
		r.header = h
		return h, io.EOF
	}
	r.header = h
	r.body = r.off
	r.remain = h.Size
	return h, nil
}

// BodyOffset is the stream offset of the current member's body.
func (r *Reader) BodyOffset() int64 { return r.body }

// Read reads the current member's body.
func (r *Reader) Read(p []byte) (int, error) {
	if r.err != nil {
		return 0, r.err
	}
	if r.remain == 0 {
		return 0, io.EOF
	}
	if int64(len(p)) > r.remain {
		p = p[:r.remain]
	}
	n, err := r.r.Read(p)
	r.off += int64(n)
	r.remain -= int64(n)
	if err == io.EOF && r.remain > 0 {
		err = io.ErrUnexpectedEOF
	}
	if err != nil && err != io.EOF {
		r.err = err
	}
	return n, err
}

func (r *Reader) skipBody() error {
	if r.remain == 0 {
		return nil
	}
	n, err := io.CopyN(io.Discard, r.r, r.remain)
	r.off += n
	r.remain -= n
	if err != nil {
		return fmt.Errorf("c1p0: truncated body: %w", err)
	}
	return nil
}

func parseOctal(b []byte) (uint64, error) {
	s := strings.TrimSpace(string(b))
	if s == "" {
		return 0, errors.New("c1p0: empty octal field")
	}
	v, err := strconv.ParseUint(s, 8, 64)
	if err != nil {
		return 0, fmt.Errorf("c1p0: bad octal %q", b)
	}
	return v, nil
}

func firstErr(errs ...error) error {
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}

// IsDir reports whether h is a directory.
func (h Header) IsDir() bool { return h.Mode&syscall.S_IFMT == syscall.S_IFDIR }

// IsSymlink reports whether h is a symlink.
func (h Header) IsSymlink() bool { return h.Mode&syscall.S_IFMT == syscall.S_IFLNK }

// IsRegular reports whether h is a regular file.
func (h Header) IsRegular() bool { return h.Mode&syscall.S_IFMT == syscall.S_IFREG }
