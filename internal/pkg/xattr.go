package pkg

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
)

func splitXattrNames(buf []byte) []string {
	var names []string
	for _, name := range bytes.Split(buf, []byte{0}) {
		if len(name) > 0 {
			names = append(names, string(name))
		}
	}
	return names
}

// QuarantineXattr reports whether name is a Gatekeeper quarantine attribute.
func QuarantineXattr(name string) bool {
	if name == "" {
		return false
	}
	base := name
	if i := strings.LastIndexByte(name, '.'); i >= 0 {
		base = name[i+1:]
	}
	return strings.EqualFold(name, "com.apple.quarantine") || strings.EqualFold(base, "quarantine")
}

// SkipXattr reports whether crate omits name when packaging or restoring.
// Finder info, resource forks, code-signing attributes and app-specific
// names are kept. Host-only metadata such as provenance is dropped.
func SkipXattr(name string) bool {
	if name == "" {
		return false
	}
	if QuarantineXattr(name) {
		return true
	}
	switch strings.ToLower(name) {
	case "com.apple.provenance",
		"com.apple.macl",
		"com.apple.metadata:kmditemwherefroms",
		"com.apple.metadata:kmditemdownloadeddate",
		"com.apple.lastuseddate#ps",
		"com.apple.lastuseddate",
		"com.apple.textencoding",
		"com.apple.decmpfs",
		"com.apple.fs.symlink":
		return true
	}
	return strings.HasPrefix(strings.ToLower(name), "com.apple.metadata:kmdlabel_")
}

func dropSkippedXattrs(attrs map[string][]byte) map[string][]byte {
	if len(attrs) == 0 {
		return nil
	}
	out := make(map[string][]byte, len(attrs))
	for name, val := range attrs {
		if SkipXattr(name) {
			continue
		}
		out[name] = val
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// readNodeAttrs collects host attributes and any AppleDouble sidecar already
// stored beside the owner. Host values win when both are present.
func readNodeAttrs(n node) (map[string][]byte, error) {
	if n.xattrsSet {
		return dropSkippedXattrs(cloneAttrs(n.xattrs)), nil
	}
	if n.image != "" {
		if _, _, ok := SplitXIP(n.image); ok {
			attrs, err := xipXattrs(n)
			return dropSkippedXattrs(attrs), err
		}
		if _, _, ok := SplitAEA(n.image); ok {
			attrs, err := aeaXattrs(n)
			return dropSkippedXattrs(attrs), err
		}
		attrs, err := dmgXattrs(n)
		return dropSkippedXattrs(attrs), err
	}
	attrs := make(map[string][]byte)
	if n.source != "" {
		names, err := listXattr(n.source)
		if err != nil && !xattrUnsupported(err) {
			return nil, err
		}
		for _, name := range names {
			if !keepXattr(name) || SkipXattr(name) {
				continue
			}
			val, err := getXattr(n.source, name)
			if err != nil {
				if xattrUnsupported(err) {
					continue
				}
				return nil, err
			}
			attrs[name] = val
		}
		sidecar := filepath.Join(filepath.Dir(n.source), "._"+filepath.Base(n.source))
		if data, err := os.ReadFile(sidecar); err == nil {
			parsed, err := decodeAppleDouble(data)
			if err == nil {
				for name, val := range parsed {
					if SkipXattr(name) {
						continue
					}
					if _, ok := attrs[name]; !ok {
						attrs[name] = val
					}
				}
			}
		}
	}
	return dropSkippedXattrs(attrs), nil
}

func xattrUnsupported(err error) bool {
	if err == nil {
		return false
	}
	s := err.Error()
	return strings.Contains(s, "not supported") || strings.Contains(s, "operation not supported") ||
		strings.Contains(s, "attribute not found") || strings.Contains(s, "no data available")
}

func isSidecarName(name string) bool {
	return strings.HasPrefix(filepath.Base(name), "._")
}

// StripExtractSkippedXattrs removes host-only attributes from AppleDouble
// sidecars left beside dest after extract. Native restore on macOS already
// skips those attributes and deletes the sidecars.
func StripExtractSkippedXattrs(dest string) error {
	info, err := os.Lstat(dest)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return stripSidecarSkippedXattrs(filepath.Join(filepath.Dir(dest), "._"+filepath.Base(dest)))
	}
	return filepath.WalkDir(dest, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasPrefix(d.Name(), "._") {
			return nil
		}
		return stripSidecarSkippedXattrs(p)
	})
}

func stripSidecarSkippedXattrs(path string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	attrs, err := decodeAppleDouble(data)
	if err != nil {
		return nil
	}
	filtered := dropSkippedXattrs(attrs)
	if len(filtered) == len(attrs) {
		return nil
	}
	if len(filtered) == 0 {
		return os.Remove(path)
	}
	return os.WriteFile(path, encodeAppleDouble(filtered), 0644)
}
