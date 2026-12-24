package pkg

import (
	"net/url"
	"path"
	"strings"
)

// IsRemote reports whether src is an http or https URL.
func IsRemote(src string) bool {
	return strings.HasPrefix(src, "http://") || strings.HasPrefix(src, "https://")
}

// SplitRemote splits an http(s) source of the form URL or URL:Inner/Path.
// The scheme colon is not treated as the inner-path separator.
func SplitRemote(src string) (rawURL, inner string, ok bool) {
	if !IsRemote(src) {
		return "", "", false
	}
	u, err := url.Parse(src)
	if err != nil || u.Host == "" || u.Scheme != "http" && u.Scheme != "https" {
		return "", "", false
	}
	if i := strings.IndexByte(u.Path, ':'); i >= 0 {
		inner = strings.TrimPrefix(u.Path[i+1:], "/")
		u.Path = u.Path[:i]
		u.RawPath = ""
		u.Fragment = ""
	}
	return u.String(), inner, true
}

func remoteExt(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return ""
	}
	return strings.ToLower(path.Ext(u.Path))
}

func remoteBase(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return ""
	}
	base := path.Base(u.Path)
	if base == "." || base == "/" {
		return ""
	}
	if i := strings.IndexByte(base, ':'); i >= 0 {
		base = base[:i]
	}
	return base
}

// RemoteBase returns the URL path basename, or empty when the URL has none.
func RemoteBase(src string) string {
	raw, inner, ok := SplitRemote(src)
	if !ok {
		return ""
	}
	if inner != "" {
		return path.Base(inner)
	}
	return remoteBase(raw)
}

func remoteArchive(src string) bool {
	if _, _, ok := SplitRemote(src); !ok {
		return false
	}
	if _, _, ok := SplitXIP(src); ok {
		return true
	}
	if _, _, ok := SplitAEA(src); ok {
		return true
	}
	_, _, ok := SplitDMG(src)
	return ok
}

func archiveExt(ext string) bool {
	switch ext {
	case ".dmg", ".img", ".udif", ".xip", ".aea":
		return true
	}
	return false
}
