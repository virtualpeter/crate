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
	img, err := koly.Open(image)
	if err != nil {
		return nil, err
	}
	vol, err := img.Volume()
	if err != nil {
		img.Close()
		return nil, err
	}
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
	image, inner, ok := SplitDMG(src)
	if !ok {
		return src, nil
	}
	if inner != "" {
		return src, nil
	}
	cache := newDMGCache()
	defer cache.close()
	vol, err := cache.volume(image)
	if err != nil {
		return "", err
	}
	apps, err := vol.Apps()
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

func resolveAppSourceIfApp(src string) (string, error) {
	if _, _, ok := SplitDMG(src); !ok {
		return src, nil
	}
	return resolveAppSource(src)
}

func dmgBase(src string) string {
	_, inner, ok := SplitDMG(src)
	if !ok {
		return filepath.Base(src)
	}
	if inner == "" {
		return filepath.Base(src)
	}
	return path.Base(inner)
}
