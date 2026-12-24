package koly

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path"
	"sort"
	"strings"
	"time"
)

// Info is one directory entry or lstat result inside a volume.
type Info struct {
	Name    string
	Path    string
	Size    int64
	Mode    os.FileMode
	ModTime time.Time
	LinkID  uint64
	Nlink   uint32
}

func (i Info) IsDir() bool { return i.Mode.IsDir() }

// Volume is an HFS+, HFSX or APFS filesystem inside a disk image.
type Volume struct {
	img  *Image
	name string
	hfs  *hfsVolume
	apfs *apfsVolume
}

// Volumes returns every HFS or APFS volume in the image.
func (img *Image) Volumes() ([]*Volume, error) {
	parts, err := img.Partitions()
	if err != nil {
		return nil, err
	}
	var out []*Volume
	for _, p := range parts {
		if !filesystemPartition(p) && p.Start != 0 {
			continue
		}
		if v, err := openHFS(img, int64(p.Start)); err == nil {
			if err := v.finish(); err != nil {
				return nil, err
			}
			name := p.Name
			if name == "" {
				name = "HFS"
			}
			out = append(out, &Volume{img: img, name: name, hfs: v})
			continue
		}
		c, err := openAPFS(img, int64(p.Start))
		if err != nil {
			continue
		}
		vols, err := c.volumes()
		if err != nil {
			return nil, err
		}
		for _, av := range vols {
			if err := av.finish(); err != nil {
				return nil, err
			}
			out = append(out, &Volume{img: img, name: av.name, apfs: av})
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("no HFS or APFS volume found")
	}
	return out, nil
}

// Volume returns the packaging volume: the sole HFS/APFS volume, the one
// that holds .app bundles when several volumes are present, or the one
// that holds .pkg installers when no volume has an app.
func (img *Image) Volume() (*Volume, error) {
	vols, err := img.Volumes()
	if err != nil {
		return nil, err
	}
	if len(vols) == 1 {
		return vols[0], nil
	}
	var withApps []*Volume
	for _, v := range vols {
		apps, err := v.apps()
		if err != nil {
			return nil, err
		}
		if len(apps) > 0 {
			withApps = append(withApps, v)
		}
	}
	if len(withApps) == 1 {
		return withApps[0], nil
	}
	if len(withApps) > 1 {
		names := make([]string, len(withApps))
		for i, v := range withApps {
			names[i] = v.name
		}
		return nil, fmt.Errorf("several volumes contain apps: %s", strings.Join(names, ", "))
	}
	var withPkgs []*Volume
	for _, v := range vols {
		pkgs, err := v.pkgs()
		if err != nil {
			return nil, err
		}
		if len(pkgs) > 0 {
			withPkgs = append(withPkgs, v)
		}
	}
	if len(withPkgs) == 1 {
		return withPkgs[0], nil
	}
	if len(withPkgs) == 0 {
		return vols[0], nil
	}
	names := make([]string, len(withPkgs))
	for i, v := range withPkgs {
		names[i] = v.name
	}
	return nil, fmt.Errorf("several volumes contain pkgs: %s", strings.Join(names, ", "))
}

// VolumeNamed returns the volume with the given name.
func (img *Image) VolumeNamed(name string) (*Volume, error) {
	vols, err := img.Volumes()
	if err != nil {
		return nil, err
	}
	for _, v := range vols {
		if v.name == name {
			return v, nil
		}
	}
	return nil, fmt.Errorf("volume %q not found", name)
}

func (v *Volume) Name() string { return v.name }

func (v *Volume) ReadDir(name string) ([]Info, error) {
	name = cleanVolPath(name)
	info, err := v.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("%s: not a directory", name)
	}
	var entries []Info
	if v.hfs != nil {
		node, err := v.hfs.lookup(name)
		if err != nil {
			return nil, err
		}
		for _, child := range v.hfs.children(node.id) {
			if hiddenHFS(child.name) {
				continue
			}
			st, err := v.hfs.stat(child, joinVol(name, child.name))
			if err != nil {
				return nil, err
			}
			entries = append(entries, st)
		}
	} else {
		ino, _, err := v.apfs.lookupPath(name)
		if err != nil {
			return nil, err
		}
		for _, e := range v.apfs.children[ino.id] {
			st, err := v.apfs.stat(e.id, joinVol(name, e.name), e.name)
			if err != nil {
				return nil, err
			}
			entries = append(entries, st)
		}
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name < entries[j].Name })
	return entries, nil
}

func (v *Volume) Lstat(name string) (Info, error) {
	name = cleanVolPath(name)
	if v.hfs != nil {
		node, err := v.hfs.lookup(name)
		if err != nil {
			return Info{}, err
		}
		return v.hfs.stat(node, name)
	}
	ino, base, err := v.apfs.lookupPath(name)
	if err != nil {
		return Info{}, err
	}
	if name == "/" {
		base = "/"
	}
	return v.apfs.stat(ino.id, name, base)
}

func (v *Volume) Open(name string) (io.ReadCloser, error) {
	data, err := v.ReadFile(name)
	if err != nil {
		return nil, err
	}
	return io.NopCloser(bytes.NewReader(data)), nil
}

func (v *Volume) ReadFile(name string) ([]byte, error) {
	name = cleanVolPath(name)
	if v.hfs != nil {
		return v.hfs.readFile(name)
	}
	return v.apfs.readFile(name)
}

func (v *Volume) Readlink(name string) (string, error) {
	name = cleanVolPath(name)
	info, err := v.Lstat(name)
	if err != nil {
		return "", err
	}
	if info.Mode&os.ModeSymlink == 0 {
		return "", fmt.Errorf("%s: not a symlink", name)
	}
	if v.apfs != nil {
		ino, _, err := v.apfs.lookupPath(name)
		if err != nil {
			return "", err
		}
		if target, ok := v.apfs.listXattrs(ino.id)["com.apple.fs.symlink"]; ok {
			return strings.TrimRight(string(target), "\x00"), nil
		}
	}
	data, err := v.ReadFile(name)
	if err != nil {
		return "", err
	}
	return strings.TrimRight(string(data), "\x00"), nil
}

func (v *Volume) Xattrs(name string) (map[string][]byte, error) {
	name = cleanVolPath(name)
	if v.hfs != nil {
		node, err := v.hfs.lookup(name)
		if err != nil {
			return nil, err
		}
		return v.hfs.xattrs(node)
	}
	ino, _, err := v.apfs.lookupPath(name)
	if err != nil {
		return nil, err
	}
	attrs := v.apfs.listXattrs(ino.id)
	delete(attrs, "com.apple.fs.symlink")
	return attrs, nil
}

func (v *Volume) apps() ([]string, error) {
	var out []string
	var walk func(string) error
	walk = func(dir string) error {
		entries, err := v.ReadDir(dir)
		if err != nil {
			return err
		}
		for _, e := range entries {
			p := joinVol(dir, e.Name)
			if e.IsDir() && strings.HasSuffix(e.Name, ".app") {
				out = append(out, p)
				continue
			}
			if e.IsDir() && e.Name != "Contents" {
				if err := walk(p); err != nil {
					return err
				}
			}
		}
		return nil
	}
	return out, walk("/")
}

// Apps lists .app bundles on the volume.
func (v *Volume) Apps() ([]string, error) { return v.apps() }

func (v *Volume) pkgs() ([]string, error) {
	var out []string
	var walk func(string) error
	walk = func(dir string) error {
		entries, err := v.ReadDir(dir)
		if err != nil {
			return err
		}
		for _, e := range entries {
			p := joinVol(dir, e.Name)
			if e.IsDir() && strings.HasSuffix(e.Name, ".app") {
				continue
			}
			if !e.IsDir() && e.Mode&os.ModeSymlink == 0 && strings.HasSuffix(e.Name, ".pkg") {
				out = append(out, p)
				continue
			}
			if e.IsDir() && e.Name != "Contents" {
				if err := walk(p); err != nil {
					return err
				}
			}
		}
		return nil
	}
	return out, walk("/")
}

// Pkgs lists flat .pkg installer files on the volume.
func (v *Volume) Pkgs() ([]string, error) { return v.pkgs() }

func cleanVolPath(name string) string {
	name = strings.ReplaceAll(name, "\\", "/")
	if name == "" || name == "." {
		return "/"
	}
	if !strings.HasPrefix(name, "/") {
		name = "/" + name
	}
	return path.Clean(name)
}

func joinVol(dir, name string) string {
	if dir == "/" {
		return "/" + name
	}
	return dir + "/" + name
}

func hiddenHFS(name string) bool {
	if name == "" {
		return true
	}
	if name[0] == 0 {
		return true
	}
	return strings.Contains(name, "HFS+ Private")
}

func modeFromUnix(unix uint32) os.FileMode {
	mode := os.FileMode(unix & 0777)
	switch unix & 0170000 {
	case 0040000:
		mode |= os.ModeDir
	case 0120000:
		mode |= os.ModeSymlink
	case 0100000:
	}
	if unix&04000 != 0 {
		mode |= os.ModeSetuid
	}
	if unix&02000 != 0 {
		mode |= os.ModeSetgid
	}
	if unix&01000 != 0 {
		mode |= os.ModeSticky
	}
	return mode
}
