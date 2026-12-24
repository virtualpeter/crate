package pkg

import (
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type download struct {
	url         string
	path        string
	disposition string
	ext         string
	size        int64
}

type fetchCache struct {
	mu    sync.Mutex
	files map[string]*download
}

func newFetchCache() *fetchCache {
	return &fetchCache{files: map[string]*download{}}
}

func (c *fetchCache) byPath(local string) *download {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, d := range c.files {
		if d.path == local {
			return d
		}
	}
	return nil
}

func (c *fetchCache) get(rawURL string) (*download, error) {
	c.mu.Lock()
	if d, ok := c.files[rawURL]; ok {
		c.mu.Unlock()
		return d, nil
	}
	c.mu.Unlock()

	d, err := fetchURL(rawURL)
	if err != nil {
		return nil, err
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if existing, ok := c.files[rawURL]; ok {
		_ = os.Remove(d.path)
		return existing, nil
	}
	c.files[rawURL] = d
	return d, nil
}

func (c *fetchCache) close(save SaveOption, id, version string) error {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	var err error
	saved := 0
	for _, d := range c.files {
		if save.Set {
			dest, nameErr := saveName(save, d, id, version)
			if nameErr != nil {
				err = nameErr
				_ = os.Remove(d.path)
				continue
			}
			if copyErr := copyDownload(d.path, dest); copyErr != nil {
				err = copyErr
			} else {
				Tracef("save %s -> %s", d.url, dest)
				saved++
			}
		}
		if rmErr := os.Remove(d.path); rmErr != nil && !os.IsNotExist(rmErr) && err == nil {
			err = rmErr
		}
	}
	c.files = map[string]*download{}
	if save.Set && saved == 0 && err == nil {
		return fmt.Errorf("--save requires an http or https source")
	}
	return err
}

func fetchURL(rawURL string) (*download, error) {
	client := &http.Client{
		Timeout: 0,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			Tracef("redirect %s", req.URL)
			if len(via) >= 10 {
				return fmt.Errorf("too many redirects")
			}
			return nil
		},
	}
	Tracef("GET %s", rawURL)
	resp, err := client.Get(rawURL)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	Tracef("GET %s -> %s", rawURL, resp.Status)
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, fmt.Errorf("%s: %s", rawURL, resp.Status)
	}

	ext := remoteExt(rawURL)
	f, err := os.CreateTemp("", "crate-dl-*")
	if err != nil {
		return nil, err
	}
	n, err := io.Copy(f, resp.Body)
	closeErr := f.Close()
	if err != nil {
		_ = os.Remove(f.Name())
		return nil, err
	}
	if closeErr != nil {
		_ = os.Remove(f.Name())
		return nil, closeErr
	}
	if ext == "" {
		if sniffed := sniffExt(f.Name()); sniffed != "" {
			ext = sniffed
		}
	}
	local := f.Name()
	if ext != "" && !strings.HasSuffix(strings.ToLower(local), ext) {
		named := local + ext
		if err := os.Rename(local, named); err != nil {
			_ = os.Remove(local)
			return nil, err
		}
		local = named
	}
	disp := dispositionName(resp.Header.Get("Content-Disposition"))
	Tracef("fetched %s bytes=%d temp=%s", rawURL, n, local)
	return &download{url: rawURL, path: local, disposition: disp, ext: ext, size: n}, nil
}

func sniffExt(name string) string {
	f, err := os.Open(name)
	if err != nil {
		return ""
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return ""
	}
	var mag [8]byte
	n, _ := f.ReadAt(mag[:], 0)
	if n >= 4 && string(mag[:4]) == "xar!" {
		return ".xip"
	}
	if n >= 4 && string(mag[:4]) == "AEA1" {
		return ".aea"
	}
	if n >= 8 && string(mag[:8]) == "encrcdsa" {
		return ".dmg"
	}
	if st.Size() >= 512 {
		var trailer [4]byte
		if _, err := f.ReadAt(trailer[:], st.Size()-512); err == nil && string(trailer[:]) == "koly" {
			return ".dmg"
		}
	}
	return ""
}

func dispositionName(v string) string {
	if v == "" {
		return ""
	}
	_, params, err := mime.ParseMediaType(v)
	if err != nil {
		return ""
	}
	name := params["filename"]
	name = filepath.Base(name)
	if name == "." || name == ".." || name == "" || strings.Contains(name, "/") {
		return ""
	}
	return name
}

func saveName(save SaveOption, d *download, id, version string) (string, error) {
	if save.Path != "" {
		return save.Path, nil
	}
	if d.disposition != "" {
		return d.disposition, nil
	}
	if base := remoteBase(d.url); base != "" && archiveExt(strings.ToLower(path.Ext(base))) {
		return base, nil
	}
	if base := remoteBase(d.url); base != "" && d.ext == "" {
		return base, nil
	}
	ext := d.ext
	if ext == "" {
		ext = strings.ToLower(path.Ext(d.path))
	}
	if id != "" && version != "" {
		return id + "-" + version + ext, nil
	}
	if base := remoteBase(d.url); base != "" {
		return base, nil
	}
	return "download" + ext, nil
}

func copyDownload(src, dest string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(dest), 0755); err != nil && filepath.Dir(dest) != "." {
		return err
	}
	out, err := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0644)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(dest)
		return err
	}
	now := time.Now()
	_ = os.Chtimes(dest, now, now)
	return nil
}

// SaveOption is --save or --save=PATH.
type SaveOption struct {
	Set  bool
	Path string
}
