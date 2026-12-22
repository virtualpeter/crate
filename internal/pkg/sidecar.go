package pkg

import (
	"fmt"
	"os"
	"path"
	"strings"
	"syscall"
)

// attachSidecars inserts pkgbuild's ._ AppleDouble entries. A file or symlink
// sidecar follows its owner; a directory sidecar follows the directory's
// subtree. The payload root gets none. Source ._ files that belong to an
// owner are consumed rather than packaged as ordinary files.
func (m *manifest) attachSidecars() error {
	owners := make(map[string]int, len(m.nodes))
	for i, n := range m.nodes {
		owners[n.name] = i
	}
	consumed := make(map[string]bool)
	sidecars := make(map[string]node)
	for i, n := range m.nodes {
		if n.name == "." || n.preserve || isSidecarName(n.name) {
			continue
		}
		attrs, err := readNodeAttrs(n)
		if err != nil {
			return fmt.Errorf("%s: %w", n.name, err)
		}
		sideName := sidecarPath(n.name)
		if _, ok := owners[sideName]; ok {
			consumed[sideName] = true
		}
		if len(attrs) == 0 {
			continue
		}
		data := encodeAppleDouble(attrs)
		sc := node{
			name: sideName, mode: 0644, unix: syscall.S_IFREG | (n.unix & 0666),
			mtime: n.mtime, size: int64(len(data)), nlink: n.nlink,
			sidecar: true, data: data, owner: n.unix,
		}
		if nlink := ownerLinkCount(m, i); nlink != 0 {
			sc.nlink = nlink
		}
		if n.group != 0 {
			sc.group = n.group
		}
		sidecars[n.name] = sc
	}

	var out []node
	var stack []string
	flush := func(dir string) {
		if sc, ok := sidecars[dir]; ok {
			out = append(out, sc)
		}
	}
	for _, n := range m.nodes {
		for len(stack) > 0 && n.name != stack[len(stack)-1] && !strings.HasPrefix(n.name, stack[len(stack)-1]+"/") {
			flush(stack[len(stack)-1])
			stack = stack[:len(stack)-1]
		}
		if consumed[n.name] {
			continue
		}
		out = append(out, n)
		if n.mode.IsDir() {
			stack = append(stack, n.name)
			continue
		}
		if sc, ok := sidecars[n.name]; ok {
			out = append(out, sc)
		}
	}
	for i := len(stack) - 1; i >= 0; i-- {
		flush(stack[i])
	}
	m.nodes = out
	m.dirs, m.firsts = nil, nil
	for i, n := range m.nodes {
		if m.dirs == nil {
			m.dirs, m.firsts = make(map[string]int), make(map[int]int)
		}
		if n.mode.IsDir() && !n.sidecar {
			m.dirs[n.name] = i
		}
		if n.group != 0 && !n.sidecar {
			if _, ok := m.firsts[n.group]; !ok {
				m.firsts[n.group] = i
			}
		}
	}
	m.sums = make([]uint32, len(m.nodes))
	m.summed = make([]bool, len(m.nodes))
	return nil
}

func sidecarPath(name string) string {
	dir, base := path.Split(name)
	return dir + "._" + base
}

func ownerLinkCount(m *manifest, i int) uint32 {
	n := m.nodes[i]
	if n.nlink != 0 {
		return n.nlink
	}
	if n.mode.IsDir() {
		return uint32(n.children + 2)
	}
	return 1
}

func (m *manifest) hasSidecars() bool {
	for _, n := range m.nodes {
		if n.sidecar {
			return true
		}
	}
	return false
}

// scanScripts describes a scripts directory. Modes are preserved, matching
// pkgbuild --scripts on this macOS.
func scanScripts(dir string) (*manifest, error) {
	info, err := os.Lstat(dir)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("%s: expected a scripts directory", dir)
	}
	m := &manifest{}
	if err := m.walk(dir, ".", false); err != nil {
		return nil, err
	}
	return m.finish(), nil
}

func scriptNames(m *manifest) (pre, post bool) {
	for _, n := range m.nodes {
		switch n.name {
		case "./preinstall":
			pre = n.mode.IsRegular()
		case "./postinstall":
			post = n.mode.IsRegular()
		}
	}
	return pre, post
}
