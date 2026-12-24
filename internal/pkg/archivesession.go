package pkg

import (
	"os"
	"time"
)

// ArchiveSession holds opened disk images, XIP archives and AEA archives
// for one command. crate build uses it so Info.plist lookup and packaging
// share one decode.
type ArchiveSession struct {
	dmgs *dmgCache
	xips *xipCache
	aeas *aeaCache
}

// NewArchiveSession returns an empty session. Close releases every archive.
func NewArchiveSession() *ArchiveSession {
	return &ArchiveSession{dmgs: newDMGCache(), xips: newXIPCache(), aeas: newAEACache()}
}

// Close releases every archive opened through the session.
func (s *ArchiveSession) Close() {
	if s == nil {
		return
	}
	s.dmgs.close()
	s.xips.close()
	s.aeas.close()
}

// ParseInfoPlist reads Contents/Info.plist, reusing an archive already opened
// in this session.
func (s *ArchiveSession) ParseInfoPlist(appPath string) (BundleInfo, error) {
	return parseInfoPlist(appPath, s)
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
