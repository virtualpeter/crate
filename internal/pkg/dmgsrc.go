package pkg

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"

	"github.com/virtualpeter/koly"
)

// SplitDMG splits a source of the form Image.dmg or Image.dmg:Inner/Path.
func SplitDMG(src string) (image, inner string, ok bool) {
	if src == "" {
		return "", "", false
	}
	if raw, inner, ok := SplitRemote(src); ok {
		ext := remoteExt(raw)
		if ext == ".dmg" || ext == ".img" || ext == ".udif" || ext == "" {
			return raw, inner, true
		}
		return "", "", false
	}
	if koly.IsImage(src) {
		return src, "", true
	}
	for i := 0; i < len(src); i++ {
		if src[i] != ':' {
			continue
		}
		left, right := src[:i], src[i+1:]
		if left != "" && koly.IsImage(left) {
			return left, strings.TrimPrefix(right, "/"), true
		}
	}
	return "", "", false
}

type dmgCache struct {
	mu   sync.Mutex
	imgs map[string]*koly.Image
	vols map[string]*koly.Volume
	stat map[string]dmgStat
}

type dmgStat struct {
	size  int64
	mtime int64
}

func newDMGCache() *dmgCache {
	return &dmgCache{imgs: map[string]*koly.Image{}, vols: map[string]*koly.Volume{}, stat: map[string]dmgStat{}}
}

func (c *dmgCache) volume(image string) (*koly.Volume, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if v, ok := c.vols[image]; ok {
		return v, nil
	}
	Tracef("open dmg %s", image)
	img, err := koly.Open(image)
	if err != nil {
		return nil, err
	}
	vol, err := img.Volume()
	if err != nil {
		img.Close()
		return nil, err
	}
	Tracef("open dmg %s volume ready", image)
	st, err := os.Stat(image)
	if err != nil {
		img.Close()
		return nil, err
	}
	c.imgs[image] = img
	c.vols[image] = vol
	c.stat[image] = dmgStat{size: st.Size(), mtime: st.ModTime().UnixNano()}
	return vol, nil
}

func (c *dmgCache) unchanged(image string) error {
	st, err := os.Stat(image)
	if err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	want, ok := c.stat[image]
	if !ok {
		return nil
	}
	if st.Size() != want.size || st.ModTime().UnixNano() != want.mtime {
		return fmt.Errorf("%s: changed while packaging", image)
	}
	return nil
}

func (c *dmgCache) close() {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, img := range c.imgs {
		_ = img.Close()
	}
	c.imgs, c.vols = map[string]*koly.Image{}, map[string]*koly.Volume{}
}

func resolveAppSource(src string) (string, error) {
	return resolveAppSourceSession(src, nil)
}

// ResolvePayload resolves a bare archive to its sole .app, or to its sole
// .pkg when a disk image has no app.
func ResolvePayload(src string) (string, error) {
	return resolvePayloadSourceSession(src, nil)
}

func resolveAppSourceSession(src string, sess *ArchiveSession) (string, error) {
	if sess != nil {
		resolved, err := sess.Resolve(src)
		if err != nil {
			return "", err
		}
		src = resolved
	} else if IsRemote(src) {
		return "", fmt.Errorf("%s: URL source needs an open session", src)
	}
	image, inner, ok := SplitArchive(src)
	if !ok {
		return src, nil
	}
	if inner != "" {
		return src, nil
	}
	apps, err := archiveAppsSession(image, sess)
	if err != nil {
		return "", err
	}
	switch len(apps) {
	case 1:
		return image + ":" + strings.TrimPrefix(apps[0], "/"), nil
	case 0:
		return "", fmt.Errorf("%s: no .app bundle found", image)
	default:
		return "", fmt.Errorf("%s contains several apps: %s", image, strings.Join(apps, ", "))
	}
}

// resolvePayloadSourceSession resolves a bare archive to its sole .app, or
// to its sole .pkg when a disk image has no app.
func resolvePayloadSourceSession(src string, sess *ArchiveSession) (string, error) {
	if sess != nil {
		resolved, err := sess.Resolve(src)
		if err != nil {
			return "", err
		}
		src = resolved
	} else if IsRemote(src) {
		return "", fmt.Errorf("%s: URL source needs an open session", src)
	}
	image, inner, ok := SplitArchive(src)
	if !ok {
		return src, nil
	}
	if inner != "" {
		return src, nil
	}
	apps, err := archiveAppsSession(image, sess)
	if err != nil {
		return "", err
	}
	switch len(apps) {
	case 1:
		return image + ":" + strings.TrimPrefix(apps[0], "/"), nil
	case 0:
		if _, _, dmg := SplitDMG(image); !dmg {
			return "", fmt.Errorf("%s: no .app bundle found", image)
		}
		pkgs, err := archivePkgsSession(image, sess)
		if err != nil {
			return "", err
		}
		switch len(pkgs) {
		case 1:
			return image + ":" + strings.TrimPrefix(pkgs[0], "/"), nil
		case 0:
			return "", fmt.Errorf("%s: no .app bundle or .pkg found", image)
		default:
			return "", fmt.Errorf("%s contains several pkgs: %s", image, strings.Join(pkgs, ", "))
		}
	default:
		return "", fmt.Errorf("%s contains several apps: %s", image, strings.Join(apps, ", "))
	}
}

func archivePkgsSession(image string, sess *ArchiveSession) ([]string, error) {
	cache := newDMGCache()
	if sess != nil {
		cache = sess.dmgs
	} else {
		defer cache.close()
	}
	vol, err := cache.volume(image)
	if err != nil {
		return nil, err
	}
	return vol.Pkgs()
}

func archiveApps(image string) ([]string, error) {
	return archiveAppsSession(image, nil)
}

func archiveAppsSession(image string, sess *ArchiveSession) ([]string, error) {
	if _, _, ok := SplitXIP(image); ok {
		if sess != nil {
			x, err := sess.xips.archive(image)
			if err != nil {
				return nil, err
			}
			return x.Apps()
		}
		x, err := OpenXIP(image)
		if err != nil {
			return nil, err
		}
		defer x.Close()
		return x.Apps()
	}
	if _, _, ok := SplitAEA(image); ok {
		if sess != nil {
			a, err := sess.aeas.archive(image)
			if err != nil {
				return nil, err
			}
			return a.Apps()
		}
		a, err := OpenAEA(image)
		if err != nil {
			return nil, err
		}
		defer a.Close()
		return a.Apps()
	}
	cache := newDMGCache()
	if sess != nil {
		cache = sess.dmgs
	} else {
		defer cache.close()
	}
	vol, err := cache.volume(image)
	if err != nil {
		return nil, err
	}
	return vol.Apps()
}

func resolveAppSourceIfApp(src string) (string, error) {
	return resolveAppSourceIfAppSession(src, nil)
}

func resolveAppSourceIfAppSession(src string, sess *ArchiveSession) (string, error) {
	if _, _, ok := SplitArchive(src); !ok {
		return src, nil
	}
	return resolveAppSourceSession(src, sess)
}

func dmgBase(src string) string {
	image, inner, ok := SplitArchive(src)
	if !ok {
		if IsRemote(src) {
			if base := remoteBase(src); base != "" {
				return base
			}
		}
		return filepath.Base(src)
	}
	if inner == "" {
		if IsRemote(image) {
			if base := remoteBase(image); base != "" {
				return base
			}
		}
		return filepath.Base(src)
	}
	return path.Base(inner)
}
