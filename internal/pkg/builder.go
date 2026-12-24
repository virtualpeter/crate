package pkg

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"time"

	"github.com/virtualpeter/gobom"
)

// BuildConfig contains configuration for building a package. Set Sources,
// or exactly one of InputDir, App and BinaryFile.
type BuildConfig struct {
	Sources         []Source // Repeatable payload inputs; dest is an absolute install path
	InputDir        string   // Directory whose contents are installed, like pkgbuild --root
	App             string   // Bundle installed by name, like pkgbuild --component
	BinaryFile      string   // Single regular file
	BinaryPath      string   // Install path for BinaryFile relative to InstallLocation
	ScriptsDir      string   // Optional pkgbuild --scripts directory
	NoXattrs        bool     // Omit AppleDouble sidecars
	OutputPath      string
	Identifier      string
	Version         string
	InstallLocation string
	// Compression selects the payload format: "legacy" or "gzip" (the
	// default) for gzip, "pbzx" for pbzx, or "latest" for pbzx unless
	// MinOSVersion is older than macOS 10.10, as pkgbuild does.
	Compression  string
	MinOSVersion string // Recorded as PackageInfo's minimumSystemVersion
	Rules        Rules  // Install behaviour recorded in PackageInfo
	Owner        string // Default payload owner; empty is root:wheel
	Metadata     []MetaRule
	// Stats, if set, is filled in by a successful Build.
	Stats *BuildStats
}

// BuildStats describes a finished build.
type BuildStats struct {
	Entries      int    // Payload entries, as PackageInfo counts them
	ContentBytes int64  // Size of the files' data before compression
	PayloadBytes int64  // Compressed Payload member
	OutputBytes  int64  // The .pkg file
	Compression  string // "gzip" or "pbzx"
	Elapsed      time.Duration
}

// defaultPbzxMinOS is recorded for a pbzx payload when no minimum macOS
// version is given.
const defaultPbzxMinOS = "12.0"

// resolveCompression reports whether the payload is pbzx, and the minimum
// system version PackageInfo records.
func resolveCompression(config BuildConfig) (pbzx bool, minOS string, err error) {
	old := false // the minimum version is before macOS 10.10
	if v := config.MinOSVersion; v != "" {
		var major, minor int
		if _, err := fmt.Sscanf(v, "%d.%d", &major, &minor); err != nil {
			if _, err := fmt.Sscanf(v, "%d", &major); err != nil {
				return false, "", fmt.Errorf("invalid minimum macOS version %q", v)
			}
		}
		old = major < 10 || major == 10 && minor < 10
	}
	switch config.Compression {
	case "", "legacy", "gzip":
	case "pbzx":
		if old {
			return false, "", fmt.Errorf("compression pbzx needs macOS 10.10 or later, not %s", config.MinOSVersion)
		}
		pbzx = true
	case "latest":
		pbzx = !old
	default:
		return false, "", fmt.Errorf("unknown compression %q (valid options: legacy, gzip, pbzx, latest)", config.Compression)
	}
	minOS = config.MinOSVersion
	if pbzx && minOS == "" {
		minOS = defaultPbzxMinOS
	}
	return pbzx, minOS, nil
}

// Build creates a macOS .pkg file from a directory, bundle or binary file.
//
// The source is walked once into an in-memory manifest of metadata. File
// contents are read once, while writing the payload, which also yields the
// BOM checksums; nothing is copied unless the mkbom backend needs a tree.
// With xardoz, the payload is compressed in parallel straight into the
// package. Sources must not change during the build; a file whose identity,
// size or modification time changes is rejected.
func Build(config BuildConfig) error {
	sess := NewArchiveSession()
	defer sess.Close()
	start := time.Now()
	var stats BuildStats
	if err := build(config, &stats, sess); err != nil {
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

func build(config BuildConfig, stats *BuildStats, sess *ArchiveSession) error {
	if sess == nil {
		sess = NewArchiveSession()
		defer sess.Close()
	}
	sources, compat, err := configSources(config)
	if err != nil {
		return err
	}
	origBinary := ""
	for i, src := range sources {
		if src.Kind == SourceBinary {
			origBinary = src.Src
		}
		local, err := sess.Resolve(src.Src)
		if err != nil {
			return fmt.Errorf("failed to read %s: %w", src.Src, err)
		}
		sources[i].Src = local
		if local != src.Src {
			Tracef("source %s -> %s", src.Src, local)
		}
	}
	if compat && sources[0].Kind == SourceBinary && config.BinaryPath == "" {
		config.BinaryPath = sess.sourceBase(origBinary)
	}
	if config.App != "" {
		if local, err := sess.Resolve(config.App); err != nil {
			return err
		} else {
			config.App = local
		}
	}
	pbzx, minOS, err := resolveCompression(config)
	if err != nil {
		return err
	}
	if err := config.Rules.Validate(); err != nil {
		return err
	}

	Tracef("build walk sources=%d", len(sources))
	var m *manifest
	if compat {
		switch sources[0].Kind {
		case SourceBinary:
			m, err = scanBinary(sources[0].Src, config.BinaryPath)
		case SourceApp:
			m, err = scanBundleSession(sources[0].Src, sess)
		default:
			m, err = scanDirectorySession(sources[0].Src, true, sess)
		}
	} else {
		if config.BinaryPath != "" {
			return fmt.Errorf("BinaryPath applies only to a single bare binary source")
		}
		config.InstallLocation = "/"
		m, err = scanAssembledSession(sources, sess)
	}
	if err != nil {
		return fmt.Errorf("failed to read package contents: %w", err)
	}
	Tracef("build walk done entries=%d", len(m.nodes))
	if err := m.applyMetadata(config, sources); err != nil {
		return fmt.Errorf("failed to apply metadata: %w", err)
	}
	if !config.NoXattrs {
		Tracef("build sidecars")
		if err := m.attachSidecars(); err != nil {
			return fmt.Errorf("failed to read extended attributes: %w", err)
		}
	}
	Tracef("build bundles")
	bundles, err := m.bundles()
	if err != nil {
		return fmt.Errorf("failed to find bundles: %w", err)
	}
	if m.component {
		// pkgbuild --component records only the named bundle, not the
		// helpers, plug-ins and frameworks inside it.
		app := config.App
		if app == "" {
			app = sources[0].Src
		}
		bundles = slices.DeleteFunc(bundles, func(b Bundle) bool {
			return b.Path != "./"+filepath.Base(filepath.Clean(app))
		})
	}

	mkbom, err := mkbomPath()
	if err != nil {
		return err
	}
	if m.hasSidecars() {
		// mkbom on the source tree does not emit AppleDouble records.
		mkbom = ""
	}
	backend, _, err := GetXARBackend()
	if err != nil {
		return fmt.Errorf("failed to get XAR backend: %w", err)
	}

	// Holds Bom and PackageInfo, plus Payload for libxar and a staged tree
	// for mkbom.
	tmpDir, err := os.MkdirTemp("", "crate-pkg-*")
	if err != nil {
		return fmt.Errorf("failed to create temp directory: %w", err)
	}
	defer removeStaging(tmpDir)

	var scripts *Scripts
	scriptsPath := ""
	if config.ScriptsDir != "" {
		if err := validateScriptsDir(config.ScriptsDir); err != nil {
			return fmt.Errorf("failed to read scripts: %w", err)
		}
		scriptsPath, scripts, err = writeScriptsArchive(config.ScriptsDir, !config.NoXattrs)
		if err != nil {
			return fmt.Errorf("failed to archive scripts: %w", err)
		}
		defer os.Remove(scriptsPath)
	}

	infoPath := filepath.Join(tmpDir, "PackageInfo")
	info := newPackageInfo(config.Identifier, config.Version, config.InstallLocation,
		PayloadInfo{NumberOfFiles: m.numberOfFiles(), InstallKBytes: m.installKBytes()}, bundles, scripts, config.Rules)
	info.MinimumSystem = minOS
	if err := WritePackageInfo(infoPath, info); err != nil {
		return fmt.Errorf("failed to create PackageInfo: %w", err)
	}
	bomPath := filepath.Join(tmpDir, "Bom")
	if mkbom != "" {
		pkgRoot := filepath.Join(tmpDir, "pkgroot")
		if err := m.stage(pkgRoot); err != nil {
			return fmt.Errorf("failed to stage package contents for mkbom: %w", err)
		}
		if err := generateWithMkBOM(mkbom, pkgRoot, bomPath); err != nil {
			return fmt.Errorf("failed to create BOM: %w", err)
		}
		if err := gobom.SetOwners(bomPath, m.owners()); err != nil {
			return fmt.Errorf("failed to create BOM: %w", err)
		}
		if names := m.preservedPaths(); len(names) > 0 {
			if err := gobom.ClearModes(bomPath, names); err != nil {
				return fmt.Errorf("failed to create BOM: %w", err)
			}
		}
		removeStaging(pkgRoot)
	}
	stats.Entries, stats.ContentBytes, stats.Compression = info.Payload.NumberOfFiles, m.contentBytes(), "gzip"
	if pbzx {
		stats.Compression = "pbzx"
	}
	payload := func(w io.Writer) error {
		Tracef("build payload compression=%s entries=%d", stats.Compression, len(m.nodes))
		counter := &countWriter{w: w}
		defer func() { stats.PayloadBytes = counter.n }()
		if err := m.writePayloadAs(counter, mkbom == "", pbzx); err != nil {
			return fmt.Errorf("failed to create payload: %w", err)
		}
		if mkbom == "" {
			entries, err := m.bomEntries()
			if err == nil {
				err = gobom.WriteEntries(bomPath, entries)
			}
			if err != nil {
				return fmt.Errorf("failed to create BOM: %w", err)
			}
		}
		return nil
	}

	if s, ok := backend.(scriptsStreamer); ok {
		err = s.StreamScripts(config.OutputPath, payload, bomPath, infoPath, scriptsPath)
	} else if s, ok := backend.(payloadStreamer); ok && scriptsPath == "" {
		err = s.Stream(config.OutputPath, payload, bomPath, infoPath)
	} else {
		err = writePayloadFile(filepath.Join(tmpDir, "Payload"), payload)
		if err == nil && scriptsPath != "" {
			err = copyFile(scriptsPath, filepath.Join(tmpDir, "Scripts"), 0644, time.Now())
		}
		if err == nil {
			err = backend.Create(tmpDir, config.OutputPath)
		}
	}
	if err != nil {
		return fmt.Errorf("failed to create XAR archive: %w", err)
	}
	Tracef("build xar %s", config.OutputPath)
	return nil
}

type countWriter struct {
	w io.Writer
	n int64
}

func (c *countWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n += int64(n)
	return n, err
}

func writePayloadFile(path string, payload func(io.Writer) error) error {
	f, err := os.Create(path)
	if err != nil {
		return fmt.Errorf("failed to create payload file: %w", err)
	}
	return errors.Join(payload(f), f.Close())
}

func removeStaging(dir string) {
	if os.RemoveAll(dir) == nil {
		return
	}
	// A read-only directory may have prevented removal of its children.
	// WalkDir visits directories before opening them and never follows links.
	_ = filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err == nil && d.IsDir() {
			return os.Chmod(path, 0700)
		}
		return err
	})
	_ = os.RemoveAll(dir)
}

// excluded reports whether a directory-input entry is left out by default:
// pkgbuild --root's .svn, CVS and .DS_Store, plus Git and Mercurial
// metadata. A worktree or submodule's .git is a file, so it is excluded
// whatever its type.
func excluded(entry interface {
	Name() string
	IsDir() bool
}) bool {
	switch entry.Name() {
	case ".git":
		return true
	case ".svn", "CVS", ".hg":
		return entry.IsDir()
	}
	return !entry.IsDir() && entry.Name() == ".DS_Store"
}

func setMode(path string, mode os.FileMode) error {
	if err := os.Chmod(path, mode); err != nil {
		return err
	}
	// Some filesystems silently strip privileged bits even on successful chmod.
	if mode&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) != 0 {
		info, err := os.Lstat(path)
		if err != nil {
			return err
		}
		if info.Mode() != mode {
			return fmt.Errorf("%s: staged mode %v, want %v", path, info.Mode(), mode)
		}
	}
	return nil
}

func configSources(config BuildConfig) ([]Source, bool, error) {
	legacy := 0
	for _, input := range []string{config.InputDir, config.App, config.BinaryFile} {
		if input != "" {
			legacy++
		}
	}
	if len(config.Sources) > 0 && legacy > 0 {
		return nil, false, fmt.Errorf("set Sources or InputDir, App or BinaryFile, not both")
	}
	if len(config.Sources) > 0 {
		if assembledSources(config.Sources) {
			return config.Sources, false, nil
		}
		return config.Sources, true, nil
	}
	if legacy != 1 {
		return nil, false, fmt.Errorf("specify exactly one of InputDir, App or BinaryFile")
	}
	switch {
	case config.BinaryFile != "":
		return []Source{{Kind: SourceBinary, Src: config.BinaryFile}}, true, nil
	case config.App != "":
		return []Source{{Kind: SourceApp, Src: config.App}}, true, nil
	default:
		return []Source{{Kind: SourceInputDir, Src: config.InputDir}}, true, nil
	}
}

func copyFile(src, dst string, mode os.FileMode, mtime time.Time) error {
	in, err := os.OpenFile(src, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return err
	}
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return errors.Join(err, in.Close())
	}
	_, err = io.Copy(out, in)
	if err := errors.Join(err, out.Close(), in.Close()); err != nil {
		return err
	}
	// Writes can clear setuid and setgid; apply the source mode last.
	if err := setMode(dst, mode); err != nil {
		return err
	}
	return os.Chtimes(dst, mtime, mtime)
}
