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

func openAEAArg(arg string) (*pkg.AEA, string, error) {
	return openAEAArgSpill(arg, false)
}

func openAEAArgSpill(arg string, spill bool) (*pkg.AEA, string, error) {
	archive, inner, ok := pkg.SplitAEA(arg)
	if !ok {
		return nil, "", fmt.Errorf("%s: not an aea archive", arg)
	}
	var (
		a   *pkg.AEA
		err error
	)
	if spill {
		a, err = pkg.OpenAEASpill(archive)
	} else {
		a, err = pkg.OpenAEA(archive)
	}
	return a, inner, err
}

func listAEA(a *pkg.AEA, root string) error {
	var walk func(string) error
	walk = func(p string) error {
		info, err := a.Lstat(p)
		if err != nil {
			return err
		}
		label := p
		if strings.HasSuffix(info.Name, ".app") && info.Mode.IsDir() {
			label += "  [app]"
			if id, ver := aeaAppMeta(a, p); id != "" {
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
		entries, err := a.ReadDir(p)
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

func aeaAppMeta(a *pkg.AEA, app string) (string, string) {
	data, err := a.ReadFile(path.Join(app, "Contents", "Info.plist"))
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

func extractAEA(a *pkg.AEA, inner, dest string) error {
	info, err := a.Lstat("/" + inner)
	if err != nil {
		return err
	}
	if info.Mode.IsDir() && filepath.Base(dest) != info.Name {
		if st, err := os.Stat(dest); err == nil && st.IsDir() {
			dest = filepath.Join(dest, info.Name)
		}
	}
	if err := a.Extract("/"+inner, dest); err != nil {
		return err
	}
	if err := restoreAEATimes(a, "/"+inner, dest); err != nil {
		return err
	}
	if runtime.GOOS == "darwin" {
		if err := restoreAEANativeAttrs(a, "/"+inner, dest); err != nil {
			return err
		}
	}
	return pkg.StripExtractSkippedXattrs(dest)
}

func restoreAEATimes(a *pkg.AEA, root, dest string) error {
	info, err := a.Lstat(root)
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
		rel, err := filepath.Rel(dest, p)
		if err != nil {
			return err
		}
		st, err := a.Lstat(path.Join(root, filepath.ToSlash(rel)))
		if err != nil {
			return err
		}
		return pkg.SetMtime(p, st.ModTime, st.Mode&os.ModeSymlink != 0)
	})
}

func restoreAEANativeAttrs(a *pkg.AEA, root, dest string) error {
	info, err := a.Lstat(root)
	if err != nil {
		return err
	}
	if err := applyAEAHostAttrs(a, root, dest); err != nil {
		return err
	}
	if !info.Mode.IsDir() {
		return nil
	}
	return filepath.WalkDir(dest, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dest, p)
		if err != nil {
			return err
		}
		volPath := root
		if rel != "." {
			volPath = path.Join(root, filepath.ToSlash(rel))
		}
		return applyAEAHostAttrs(a, volPath, p)
	})
}

func applyAEAHostAttrs(a *pkg.AEA, volPath, host string) error {
	attrs, err := a.Xattrs(volPath)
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

func aeaInnerApp(a *pkg.AEA, arg, inner string) (string, error) {
	if inner != "" {
		return inner, nil
	}
	apps, err := a.Apps()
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
