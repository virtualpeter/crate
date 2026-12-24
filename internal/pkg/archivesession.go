package pkg

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"time"
)

// ArchiveSession holds opened disk images, XIP archives and AEA archives
// for one command. crate build uses it so Info.plist lookup and packaging
// share one decode. URL sources are downloaded once and reused.
type ArchiveSession struct {
	dmgs     *dmgCache
	xips     *xipCache
	aeas     *aeaCache
	fetches  *fetchCache
	save     SaveOption
	id       string
	version  string
	finished bool
}

// NewArchiveSession returns an empty session. Close releases every archive.
func NewArchiveSession() *ArchiveSession {
	return &ArchiveSession{
		dmgs: newDMGCache(), xips: newXIPCache(), aeas: newAEACache(),
		fetches: newFetchCache(),
	}
}

// SetSave records --save for URL downloads held by this session.
func (s *ArchiveSession) SetSave(opt SaveOption) {
	if s != nil {
		s.save = opt
	}
}

// SetPackageName records the package id and version used to name a --save
// file when the URL has no useful basename.
func (s *ArchiveSession) SetPackageName(id, version string) {
	if s != nil {
		s.id, s.version = id, version
	}
}

// Resolve downloads an http(s) source if needed and returns a local path.
// Archive sources keep any :Inner suffix.
func (s *ArchiveSession) Resolve(src string) (string, error) {
	raw, inner, remote := SplitRemote(src)
	if !remote {
		return src, nil
	}
	if s == nil || s.fetches == nil {
		return "", fmt.Errorf("%s: URL source needs an open session", src)
	}
	d, err := s.fetches.get(raw)
	if err != nil {
		return "", err
	}
	if inner != "" {
		return d.path + ":" + inner, nil
	}
	return d.path, nil
}

func (s *ArchiveSession) sourceBase(src string) string {
	if src == "" {
		return ""
	}
	if raw, inner, ok := SplitRemote(src); ok {
		if inner != "" {
			return path.Base(inner)
		}
		if d := s.downloadFor(raw); d != nil && d.disposition != "" && remoteBase(raw) == "" {
			return d.disposition
		}
		if base := remoteBase(raw); base != "" {
			return base
		}
		if d := s.downloadFor(raw); d != nil && d.disposition != "" {
			return d.disposition
		}
	}
	local, inner := src, ""
	if image, in, ok := SplitArchive(src); ok {
		local, inner = image, in
	}
	if inner != "" {
		return path.Base(inner)
	}
	if d := s.downloadByPath(local); d != nil {
		if base := remoteBase(d.url); base != "" {
			return base
		}
		if d.disposition != "" {
			return d.disposition
		}
	}
	return filepath.Base(local)
}

func (s *ArchiveSession) downloadFor(rawURL string) *download {
	if s == nil || s.fetches == nil {
		return nil
	}
	s.fetches.mu.Lock()
	defer s.fetches.mu.Unlock()
	return s.fetches.files[rawURL]
}

func (s *ArchiveSession) downloadByPath(local string) *download {
	if s == nil {
		return nil
	}
	return s.fetches.byPath(local)
}

// Close releases every archive and removes temporary downloads.
func (s *ArchiveSession) Close() {
	_ = s.Finish()
}

// Finish saves URL downloads when --save is set, then removes temp files.
func (s *ArchiveSession) Finish() error {
	if s == nil || s.finished {
		return nil
	}
	s.finished = true
	s.dmgs.close()
	s.xips.close()
	s.aeas.close()
	return s.fetches.close(s.save, s.id, s.version)
}

// ParseInfoPlist reads Contents/Info.plist, reusing an archive already opened
// in this session.
func (s *ArchiveSession) ParseInfoPlist(appPath string) (BundleInfo, error) {
	return parseInfoPlist(appPath, s)
}

// SourceVersion reads an app or vendor package version in this session.
func (s *ArchiveSession) SourceVersion(src string) (string, error) {
	return sourceVersion(src, s)
}

// ResolvePayload resolves a bare archive to its sole app or vendor pkg.
func (s *ArchiveSession) ResolvePayload(src string) (string, error) {
	return resolvePayloadSourceSession(src, s)
}

// ReadPackageMeta reads vendor package metadata in this session.
func (s *ArchiveSession) ReadPackageMeta(src string) (PackageMeta, error) {
	return readPackageMeta(src, s)
}

// Build creates a package, reusing archives already opened in this session.
func (s *ArchiveSession) Build(config BuildConfig) error {
	start := time.Now()
	var stats BuildStats
	if err := build(config, &stats, s); err != nil {
		return err
	}
	stats.Elapsed = time.Since(start)
	if fi, err := os.Stat(config.OutputPath); err == nil {
		stats.OutputBytes = fi.Size()
	}
	if config.Stats != nil {
		*config.Stats = stats
	}
	return nil
}
