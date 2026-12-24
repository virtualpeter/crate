package pkg

import (
	"fmt"
	"path"
	"path/filepath"
	"strings"
)

// Source kinds accepted by BuildConfig.Sources.
const (
	SourceApp      = "app"
	SourceInputDir = "inputdir"
	SourceBinary   = "binary"
	SourceFile     = "file"
)

// Source is one payload input. Dest is an absolute install path, or empty
// to use the kind's default on an assembled build. A single source with an
// empty Dest is a compat build and keeps today's payload layout.
// Owner, Mode, FileMode, DirMode and Xattrs apply to every entry the source
// contributes, unless a metadata path rule overrides them.
type Source struct {
	Kind      string
	Src       string
	Dest      string
	Owner     string
	Mode      string
	FileMode  string
	DirMode   string
	Xattrs    map[string]string
	XattrsSet bool
}

// ParseSourceArg splits dest==src. --file requires dest; the other kinds
// accept a bare src.
func ParseSourceArg(kind, arg string) (Source, error) {
	if arg == "" {
		return Source{}, fmt.Errorf("--%s requires a path", kind)
	}
	dest, src, hasDest := strings.Cut(arg, "==")
	if !hasDest {
		if kind == SourceFile {
			return Source{}, fmt.Errorf("--file requires dest==src")
		}
		return Source{Kind: kind, Src: arg}, nil
	}
	if dest == "" || src == "" {
		return Source{}, fmt.Errorf("--%s: dest==src needs both sides", kind)
	}
	cleaned, err := cleanDest(dest)
	if err != nil {
		return Source{}, fmt.Errorf("--%s: %w", kind, err)
	}
	return Source{Kind: kind, Src: src, Dest: cleaned}, nil
}

func cleanDest(dest string) (string, error) {
	if !strings.HasPrefix(dest, "/") {
		return "", fmt.Errorf("destination %q must be an absolute install path", dest)
	}
	for _, part := range strings.Split(dest, "/") {
		if part == ".." {
			return "", fmt.Errorf("destination %q must not contain ..", dest)
		}
	}
	trailing := strings.HasSuffix(dest, "/")
	cleaned := path.Clean(dest)
	if trailing && cleaned != "/" {
		cleaned += "/"
	}
	return cleaned, nil
}

func assembledSources(sources []Source) bool {
	if len(sources) != 1 {
		return true
	}
	s := sources[0]
	return s.Kind == SourceFile || s.Dest != ""
}

func resolveAssembled(sources []Source) ([]Source, error) {
	return resolveAssembledSession(sources, nil)
}

func resolveAssembledSession(sources []Source, sess *ArchiveSession) ([]Source, error) {
	out := make([]Source, len(sources))
	for i, s := range sources {
		if s.Src == "" {
			return nil, fmt.Errorf("%s source is missing a path", s.Kind)
		}
		orig := s.Src
		if s.Kind == SourceApp {
			resolved, err := resolveAppSourceSession(s.Src, sess)
			if err != nil {
				return nil, err
			}
			s.Src = resolved
		} else if sess != nil {
			resolved, err := sess.Resolve(s.Src)
			if err != nil {
				return nil, err
			}
			s.Src = resolved
		} else if IsRemote(s.Src) {
			return nil, fmt.Errorf("%s: URL source needs an open session", s.Src)
		}
		dest := s.Dest
		if dest == "" {
			switch s.Kind {
			case SourceApp:
				dest = "/Applications"
			case SourceInputDir:
				dest = "/usr/local"
			case SourceBinary:
				dest = "/usr/local/bin/"
			case SourceFile:
				return nil, fmt.Errorf("--file requires dest==src")
			default:
				return nil, fmt.Errorf("unknown source kind %q", s.Kind)
			}
		}
		cleaned, err := cleanDest(dest)
		if err != nil {
			return nil, err
		}
		switch s.Kind {
		case SourceApp:
			if !strings.HasSuffix(strings.TrimSuffix(cleaned, "/"), ".app") {
				cleaned = path.Join(strings.TrimSuffix(cleaned, "/"), dmgBase(s.Src))
			} else {
				cleaned = strings.TrimSuffix(cleaned, "/")
			}
		case SourceBinary, SourceFile:
			if strings.HasSuffix(cleaned, "/") {
				base := filepath.Base(s.Src)
				if sess != nil {
					base = sess.sourceBase(orig)
				} else if IsRemote(orig) {
					base = RemoteBase(orig)
				}
				cleaned = path.Join(cleaned, base)
			}
		case SourceInputDir:
			cleaned = strings.TrimSuffix(cleaned, "/")
			if cleaned == "" {
				cleaned = "/"
			}
		}
		s.Dest = cleaned
		out[i] = s
	}
	return out, nil
}

func payloadName(dest string) string {
	if dest == "/" {
		return "."
	}
	return "." + dest
}
