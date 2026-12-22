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

// readNodeAttrs collects host attributes and any AppleDouble sidecar already
// stored beside the owner. Host values win when both are present.
func readNodeAttrs(n node) (map[string][]byte, error) {
	if n.xattrsSet {
		if len(n.xattrs) == 0 {
			return nil, nil
		}
		return cloneAttrs(n.xattrs), nil
	}
	if n.image != "" {
		return dmgXattrs(n)
	}
	attrs := make(map[string][]byte)
	if n.source != "" {
		names, err := listXattr(n.source)
		if err != nil && !xattrUnsupported(err) {
			return nil, err
		}
		for _, name := range names {
			if !keepXattr(name) {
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
					if _, ok := attrs[name]; !ok {
						attrs[name] = val
					}
				}
			}
		}
	}
	if len(attrs) == 0 {
		return nil, nil
	}
	return attrs, nil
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
