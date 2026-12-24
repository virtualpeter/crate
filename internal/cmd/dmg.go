package cmd

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"

	"crate/internal/pkg"
	"github.com/virtualpeter/koly"
)

func VersionCommand(args []string) error {
	cli, err := parseArchiveCLI("version", args)
	if err != nil {
		return err
	}
	if err := needArgs("version Image.dmg[:App.app|Name.pkg]", cli.args, 1, 1); err != nil {
		return err
	}
	return withArchiveSession(cli, func(sess *pkg.ArchiveSession) error {
		local, err := resolveCLIArg(sess, cli.args[0])
		if err != nil {
			return err
		}
		ver, err := sess.SourceVersion(local)
		if err != nil {
			return err
		}
		fmt.Println(ver)
		return nil
	})
}

func VerifyCommand(args []string) error {
	cli, err := parseArchiveCLI("verify", args)
	if err != nil {
		return err
	}
	if err := needArgs("verify Image.dmg", cli.args, 1, 1); err != nil {
		return err
	}
	return withArchiveSession(cli, func(sess *pkg.ArchiveSession) error {
		local, err := resolveCLIArg(sess, cli.args[0])
		if err != nil {
			return err
		}
		if _, _, ok := pkg.SplitXIP(local); ok {
			x, _, err := openXIPArgSpill(local, true)
			if err != nil {
				return err
			}
			defer x.Close()
			return x.Verify()
		}
		if _, _, ok := pkg.SplitAEA(local); ok {
			a, _, err := openAEAArgSpill(local, true)
			if err != nil {
				return err
			}
			defer a.Close()
			return a.Verify()
		}
		image, _, err := openDMGArg(local)
		if err != nil {
			return err
		}
		defer image.Close()
		return image.Verify()
	})
}

func ListCommand(args []string) error {
	cli, err := parseArchiveCLI("ls", args)
	if err != nil {
		return err
	}
	if err := needArgs("ls Image.dmg[:path]", cli.args, 1, 1); err != nil {
		return err
	}
	return withArchiveSession(cli, func(sess *pkg.ArchiveSession) error {
		local, err := resolveCLIArg(sess, cli.args[0])
		if err != nil {
			return err
		}
		if _, _, ok := pkg.SplitXIP(local); ok {
			x, inner, err := openXIPArg(local)
			if err != nil {
				return err
			}
			defer x.Close()
			root := "/"
			if inner != "" {
				root = "/" + strings.TrimPrefix(inner, "/")
			}
			return listXIP(x, root)
		}
		if _, _, ok := pkg.SplitAEA(local); ok {
			a, inner, err := openAEAArg(local)
			if err != nil {
				return err
			}
			defer a.Close()
			root := "/"
			if inner != "" {
				root = "/" + strings.TrimPrefix(inner, "/")
			}
			return listAEA(a, root)
		}
		image, inner, err := openDMGArg(local)
		if err != nil {
			return err
		}
		defer image.Close()
		vol, err := image.Volume()
		if err != nil {
			return err
		}
		root := "/"
		if inner != "" {
			root = "/" + strings.TrimPrefix(inner, "/")
		}
		return listVolume(vol, root)
	})
}

func ExtractCommand(args []string) error {
	cli, err := parseArchiveCLI("extract", args)
	if err != nil {
		return err
	}
	if err := needArgs("extract Image.dmg[:path] [dest]", cli.args, 1, 2); err != nil {
		return err
	}
	return withArchiveSession(cli, func(sess *pkg.ArchiveSession) error {
		return extractResolved(sess, cli.args)
	})
}

func extractResolved(sess *pkg.ArchiveSession, args []string) error {
	local, err := resolveCLIArg(sess, args[0])
	if err != nil {
		return err
	}
	args = append([]string{local}, args[1:]...)
	if len(args) < 1 || len(args) > 2 {
		return fmt.Errorf("usage: crate extract Image.dmg[:path] [dest]")
	}
	if _, _, ok := pkg.SplitXIP(args[0]); ok {
		x, inner, err := openXIPArgSpill(args[0], true)
		if err != nil {
			return err
		}
		defer x.Close()
		inner, err = xipInnerApp(x, args[0], inner)
		if err != nil {
			return err
		}
		dest := "."
		if len(args) == 2 {
			dest = args[1]
		}
		return extractXIP(x, inner, dest)
	}
	if _, _, ok := pkg.SplitAEA(args[0]); ok {
		a, inner, err := openAEAArgSpill(args[0], true)
		if err != nil {
			return err
		}
		defer a.Close()
		inner, err = aeaInnerApp(a, args[0], inner)
		if err != nil {
			return err
		}
		dest := "."
		if len(args) == 2 {
			dest = args[1]
		}
		return extractAEA(a, inner, dest)
	}
	image, inner, err := openDMGArg(args[0])
	if err != nil {
		return err
	}
	defer image.Close()
	vol, err := image.Volume()
	if err != nil {
		return err
	}
	if inner == "" {
		resolved, err := sess.ResolvePayload(args[0])
		if err != nil {
			return err
		}
		_, inner, _ = pkg.SplitDMG(resolved)
		if inner == "" {
			return fmt.Errorf("%s: no .app bundle or .pkg found", args[0])
		}
	}
	dest := "."
	if len(args) == 2 {
		dest = args[1]
	}
	info, err := vol.Lstat("/" + inner)
	if err != nil {
		return err
	}
	if info.IsDir() && filepath.Base(dest) != info.Name {
		if st, err := os.Stat(dest); err == nil && st.IsDir() {
			dest = filepath.Join(dest, info.Name)
		}
	} else if !info.IsDir() {
		if st, err := os.Stat(dest); err == nil && st.IsDir() {
			dest = filepath.Join(dest, info.Name)
		}
	}
	if err := vol.Extract("/"+inner, dest); err != nil {
		return err
	}
	if err := restoreTimes(vol, "/"+inner, dest); err != nil {
		return err
	}
	if runtime.GOOS == "darwin" {
		if err := restoreNativeAttrs(vol, "/"+inner, dest); err != nil {
			return err
		}
	}
	return pkg.StripExtractSkippedXattrs(dest)
}

func openDMGArg(arg string) (*koly.Image, string, error) {
	imagePath, inner, ok := pkg.SplitDMG(arg)
	if !ok {
		if koly.IsImage(arg) {
			imagePath, inner, ok = arg, "", true
		}
	}
	if !ok {
		return nil, "", fmt.Errorf("%s: not a disk image", arg)
	}
	pkg.Tracef("open dmg %s", imagePath)
	img, err := koly.Open(imagePath)
	return img, inner, err
}

func listVolume(vol *koly.Volume, root string) error {
	var walk func(string) error
	walk = func(p string) error {
		info, err := vol.Lstat(p)
		if err != nil {
			return err
		}
		label := p
		if strings.HasSuffix(info.Name, ".app") && info.IsDir() {
			label += "  [app]"
			if id, ver := appMeta(vol, p); id != "" {
				label += " " + id
				if ver != "" {
					label += " " + ver
				}
			}
		}
		if strings.HasSuffix(info.Name, ".pkg") && !info.IsDir() {
			label += "  [pkg]"
			if id, ver := pkgMeta(vol, p); id != "" || ver != "" {
				if id != "" {
					label += " " + id
				}
				if ver != "" {
					label += " " + ver
				}
			}
		}
		fmt.Println(label)
		if !info.IsDir() {
			return nil
		}
		entries, err := vol.ReadDir(p)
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

func pkgMeta(vol *koly.Volume, name string) (string, string) {
	data, err := vol.ReadFile(name)
	if err != nil {
		return "", ""
	}
	meta, err := pkg.ParsePackageMetaBytes(data)
	if err != nil {
		return "", ""
	}
	return meta.Identifier, meta.Version
}

func appMeta(vol *koly.Volume, app string) (string, string) {
	data, err := vol.ReadFile(path.Join(app, "Contents", "Info.plist"))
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

func restoreTimes(vol *koly.Volume, root, dest string) error {
	info, err := vol.Lstat(root)
	if err != nil {
		return err
	}
	if err := pkg.SetMtime(dest, info.ModTime, info.Mode&os.ModeSymlink != 0); err != nil {
		return err
	}
	if !info.IsDir() {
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
		st, err := vol.Lstat(path.Join(root, filepath.ToSlash(rel)))
		if err != nil {
			return err
		}
		return pkg.SetMtime(p, st.ModTime, st.Mode&os.ModeSymlink != 0)
	})
}

func restoreNativeAttrs(vol *koly.Volume, root, dest string) error {
	info, err := vol.Lstat(root)
	if err != nil {
		return err
	}
	target := dest
	if err := applyHostAttrs(vol, root, target); err != nil {
		return err
	}
	if !info.IsDir() {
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
		return applyHostAttrs(vol, volPath, p)
	})
}

func applyHostAttrs(vol *koly.Volume, volPath, host string) error {
	attrs, err := vol.Xattrs(volPath)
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
