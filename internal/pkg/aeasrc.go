package pkg

import (
	"strings"

	"github.com/virtualpeter/aea"
)

// IsAEA reports whether path looks like an Apple .aea archive.
func IsAEA(name string) bool {
	return aea.IsAEA(name)
}

// SplitAEA splits a source of the form Archive.aea or Archive.aea:Inner/Path.
func SplitAEA(src string) (archive, inner string, ok bool) {
	if src == "" {
		return "", "", false
	}
	if raw, inner, ok := SplitRemote(src); ok {
		if remoteExt(raw) == ".aea" {
			return raw, inner, true
		}
		return "", "", false
	}
	if IsAEA(src) {
		return src, "", true
	}
	for i := 0; i < len(src); i++ {
		if src[i] != ':' {
			continue
		}
		left, right := src[:i], src[i+1:]
		if left != "" && IsAEA(left) {
			return left, strings.TrimPrefix(right, "/"), true
		}
	}
	return "", "", false
}

// AEA is an opened Apple .aea archive.
type AEA = aea.Archive

// AEAInfo is one indexed member of a .aea archive.
type AEAInfo = aea.Info

// OpenAEA verifies path and indexes its Apple Archive payload without
// writing it to disk.
func OpenAEA(name string) (*AEA, error) {
	a, err := aea.Open(name)
	if err != nil {
		return nil, err
	}
	Tracef("open aea %s", name)
	return a, nil
}

// OpenAEASpill indexes name and writes the decoded payload to a temp file
// during that same pass. Close removes the temp file.
func OpenAEASpill(name string) (*AEA, error) {
	Tracef("spill aea start %s", name)
	a, err := aea.OpenSpill(name)
	if err != nil {
		return nil, err
	}
	Tracef("spill aea finish %s", name)
	Tracef("open aea %s spill=true", name)
	return a, nil
}

// WriteSampleAEA writes a tiny generated .aea containing Sample.app.
func WriteSampleAEA(dest string) error {
	return aea.WriteSigned(dest, aea.SampleArchive(), nil, nil, aea.WriteOptions{SegmentSize: 256})
}
