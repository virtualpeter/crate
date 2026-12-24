package main

import (
	"runtime/debug"
	"strings"
)

// version is set by the linker: -X main.version=<tag-or-commit>.
// An empty value means crate --version should read the Go VCS stamp.
var version string

func crateVersion() string {
	if version != "" {
		return version
	}
	return vcsVersion()
}

func vcsVersion() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return "devel"
	}
	if rel := releaseVersion(info.Main.Version); rel != "" {
		if strings.HasSuffix(info.Main.Version, "+dirty") {
			rel += "-dirty"
		}
		return rel
	}
	var rev, modified string
	for _, s := range info.Settings {
		switch s.Key {
		case "vcs.revision":
			rev = s.Value
		case "vcs.modified":
			modified = s.Value
		}
	}
	if rev == "" {
		return "devel"
	}
	if len(rev) > 7 {
		rev = rev[:7]
	}
	if modified == "true" {
		rev += "-dirty"
	}
	return rev
}

func releaseVersion(v string) string {
	v = strings.TrimSuffix(v, "+dirty")
	if i := strings.IndexByte(v, '+'); i >= 0 {
		v = v[:i]
	}
	if v == "" || v == "(devel)" || isPseudoVersion(v) {
		return ""
	}
	return v
}

// isPseudoVersion reports a Go module pseudo-version, which ends in a
// 12-digit commit prefix rather than a tag.
func isPseudoVersion(v string) bool {
	i := strings.LastIndexByte(v, '-')
	if i < 0 || i+13 != len(v) {
		return false
	}
	for _, c := range v[i+1:] {
		if c < '0' || c > '9' && (c < 'a' || c > 'f') {
			return false
		}
	}
	return strings.Contains(v[:i], "-")
}
