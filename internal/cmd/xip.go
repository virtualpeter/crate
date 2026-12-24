package cmd

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"

	"crate/internal/pkg"
)

func openXIPArg(arg string) (*pkg.XIP, string, error) {
	return openXIPArgSpill(arg, false)
}

func openXIPArgSpill(arg string, spill bool) (*pkg.XIP, string, error) {
	archive, inner, ok := pkg.SplitXIP(arg)
	if !ok {
		return nil, "", fmt.Errorf("%s: not a xip archive", arg)
	}
	var (
		x   *pkg.XIP
		err error
	)
	if spill {
		x, err = pkg.OpenXIPSpill(archive)
	} else {
		x, err = pkg.OpenXIP(archive)
	}
	return x, inner, err
}

func listXIP(x *pkg.XIP, root string) error {
	var walk func(string) error
	walk = func(p string) error {
		info, err := x.Lstat(p)
		if err != nil {
			return err
		}
		label := p
		if strings.HasSuffix(info.Name, ".app") && info.Mode.IsDir() {
			label += "  [app]"
			if id, ver := xipAppMeta(x, p); id != "" {
				label += " " + id
				if ver != "" {
					label += " " + ver
				}
			}
		}
		fmt.Println(label)
		if !info.Mode.IsDir() {
			return nil
		}
		entries, err := x.ReadDir(p)
		if err != nil {
			return err
		}
		for _, e := range entries {
			child := path.Join(p, e.Name)
			if p == "/" {
				child = "/" + e.Name
			}
			if err := walk(child); err != nil {
				return err
			}
		}
		return nil
	}
	return walk(root)
}

func xipAppMeta(x *pkg.XIP, app string) (string, string) {
	data, err := x.ReadFile(path.Join(app, "Contents", "Info.plist"))
	if err != nil {
		return "", ""
	}
	info, err := pkg.ParseInfoPlistBytes(data)
	if err != nil {
		return "", ""
	}
	ver := info.ShortVersion
	if ver == "" {
		ver = info.Version
	}
	return info.Identifier, ver
}

func extractXIP(x *pkg.XIP, inner, dest string) error {
	info, err := x.Lstat("/" + inner)
	if err != nil {
		return err
	}
	if info.Mode.IsDir() && filepath.Base(dest) != info.Name {
		if st, err := os.Stat(dest); err == nil && st.IsDir() {
			dest = filepath.Join(dest, info.Name)
		}
	}
	if err := x.Extract("/"+inner, dest); err != nil {
		return err
	}
	if err := restoreXIPTimes(x, "/"+inner, dest); err != nil {
		return err
	}
	if runtime.GOOS == "darwin" {
		if err := restoreXIPNativeAttrs(x, "/"+inner, dest); err != nil {
			return err
		}
	}
	return pkg.StripExtractSkippedXattrs(dest)
}

func restoreXIPTimes(x *pkg.XIP, root, dest string) error {
	info, err := x.Lstat(root)
	if err != nil {
		return err
	}
	if err := pkg.SetMtime(dest, info.ModTime, info.Mode&os.ModeSymlink != 0); err != nil {
		return err
	}
	if !info.Mode.IsDir() {
		return nil
	}
	return filepath.WalkDir(dest, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == dest {
			return nil
		}
		if strings.HasPrefix(d.Name(), "._") {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(dest, p)
		if err != nil {
			return err
		}
		st, err := x.Lstat(path.Join(root, filepath.ToSlash(rel)))
		if err != nil {
			return err
		}
		return pkg.SetMtime(p, st.ModTime, st.Mode&os.ModeSymlink != 0)
	})
}

func restoreXIPNativeAttrs(x *pkg.XIP, root, dest string) error {
	info, err := x.Lstat(root)
	if err != nil {
		return err
	}
	if err := applyXIPHostAttrs(x, root, dest); err != nil {
		return err
	}
	if !info.Mode.IsDir() {
		return nil
	}
	return filepath.WalkDir(dest, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if strings.HasPrefix(d.Name(), "._") {
			_ = os.Remove(p)
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(dest, p)
		if err != nil {
			return err
		}
		volPath := root
		if rel != "." {
			volPath = path.Join(root, filepath.ToSlash(rel))
		}
		return applyXIPHostAttrs(x, volPath, p)
	})
}

func applyXIPHostAttrs(x *pkg.XIP, volPath, host string) error {
	attrs, err := x.Xattrs(volPath)
	if err != nil {
		return err
	}
	for name, val := range attrs {
		if pkg.SkipXattr(name) {
			continue
		}
		if err := pkg.SetXattr(host, name, val); err != nil {
			return err
		}
	}
	return nil
}

func xipInnerApp(x *pkg.XIP, arg, inner string) (string, error) {
	if inner != "" {
		return inner, nil
	}
	apps, err := x.Apps()
	if err != nil {
		return "", err
	}
	switch len(apps) {
	case 1:
		return strings.TrimPrefix(apps[0], "/"), nil
	case 0:
		return "", fmt.Errorf("%s: no .app bundle found", arg)
	default:
		return "", fmt.Errorf("%s contains several apps: %s", arg, strings.Join(apps, ", "))
	}
}
