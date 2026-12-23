package pkg

import (
	"fmt"
	"os"
	"path"
	"strings"
)

// MetaRule overrides owner, mode or xattrs for one install path. A path
// ending in / matches that directory and everything under it. Any other
// path is an exact match.
type MetaRule struct {
	Path      string
	Owner     string
	Mode      string
	FileMode  string
	DirMode   string
	Xattrs    map[string]string
	XattrsSet bool
}

type metaFields struct {
	owner     *ownerPair
	mode      *uint32
	fileMode  *uint32
	dirMode   *uint32
	xattrs    map[string][]byte
	xattrsSet bool
}

type ownerPair struct{ uid, gid uint32 }

type preparedRule struct {
	path   string
	prefix bool
	fields metaFields
}

func parseMetaFields(owner, mode, fileMode, dirMode string, xattrs map[string]string, xattrsSet bool) (metaFields, error) {
	var f metaFields
	if owner != "" {
		uid, gid, err := ParseOwner(owner)
		if err != nil {
			return f, err
		}
		f.owner = &ownerPair{uid, gid}
	}
	if mode != "" {
		n, err := ParseMode(mode)
		if err != nil {
			return f, err
		}
		f.mode = &n
	}
	if fileMode != "" {
		n, err := ParseMode(fileMode)
		if err != nil {
			return f, err
		}
		f.fileMode = &n
	}
	if dirMode != "" {
		n, err := ParseMode(dirMode)
		if err != nil {
			return f, err
		}
		f.dirMode = &n
	}
	if f.mode != nil && (f.fileMode != nil || f.dirMode != nil) {
		return f, fmt.Errorf("mode cannot be combined with file-mode or dir-mode")
	}
	if xattrsSet {
		attrs := make(map[string][]byte, len(xattrs))
		for name, value := range xattrs {
			if name == "" {
				return f, fmt.Errorf("xattr name must not be empty")
			}
			attrs[name] = []byte(value)
		}
		f.xattrs, f.xattrsSet = attrs, true
	}
	return f, nil
}

func sourceFields(s Source) (metaFields, error) {
	return parseMetaFields(s.Owner, s.Mode, s.FileMode, s.DirMode, s.Xattrs, s.XattrsSet)
}

func ruleFields(r MetaRule) (metaFields, error) {
	return parseMetaFields(r.Owner, r.Mode, r.FileMode, r.DirMode, r.Xattrs, r.XattrsSet)
}

func (f metaFields) empty() bool {
	return f.owner == nil && f.mode == nil && f.fileMode == nil && f.dirMode == nil && !f.xattrsSet
}

func (m *manifest) applyMetadata(config BuildConfig, sources []Source) error {
	uid, gid, err := ParseOwner(config.Owner)
	if err != nil {
		return err
	}
	sourceMeta := make([]metaFields, len(sources))
	for i, s := range sources {
		fields, err := sourceFields(s)
		if err != nil {
			return fmt.Errorf("%s: %w", s.Kind, err)
		}
		sourceMeta[i] = fields
		if fields.mode != nil && sourceIsTree(m, i, len(sources) == 1) {
			return fmt.Errorf("%s: mode applies to a single file; use file-mode and dir-mode for a tree", s.Kind)
		}
	}

	rules := make([]preparedRule, 0, len(config.Metadata))
	seenExact := make(map[string]bool)
	seenPrefix := make(map[string]bool)
	for _, rule := range config.Metadata {
		cleaned, prefix, err := cleanMetaPath(rule.Path)
		if err != nil {
			return err
		}
		fields, err := ruleFields(rule)
		if err != nil {
			return fmt.Errorf("metadata %s: %w", rule.Path, err)
		}
		if fields.empty() {
			return fmt.Errorf("metadata %s: set owner, mode, file-mode, dir-mode or xattrs", rule.Path)
		}
		if prefix && fields.mode != nil {
			return fmt.Errorf("metadata %s: mode applies to an exact path; use file-mode and dir-mode for a directory", rule.Path)
		}
		if prefix {
			if seenPrefix[cleaned] {
				return fmt.Errorf("metadata %s: duplicate path", rule.Path)
			}
			seenPrefix[cleaned] = true
		} else {
			if seenExact[cleaned] {
				return fmt.Errorf("metadata %s: duplicate path", rule.Path)
			}
			seenExact[cleaned] = true
		}
		rules = append(rules, preparedRule{path: cleaned, prefix: prefix, fields: fields})
	}

	matched := make([]bool, len(rules))
	install := config.InstallLocation
	if m.assembled {
		install = "/"
	}
	for i := range m.nodes {
		n := &m.nodes[i]
		if n.sidecar {
			continue
		}
		preserved := m.zeroRoot() && i == 0
		abs := installPath(m, n.name, install)
		var exact *preparedRule
		var prefixes []preparedRule
		for j := range rules {
			rule := rules[j]
			if rule.prefix {
				if !metaPrefixMatch(abs, rule.path, n.mode.IsDir()) {
					continue
				}
				prefixes = append(prefixes, rule)
				matched[j] = true
				if preserved && abs == strings.TrimSuffix(rule.path, "/") {
					return fmt.Errorf("metadata %s names a preserved directory", rule.path)
				}
				continue
			}
			if abs == rule.path {
				exact = &rules[j]
				matched[j] = true
				if preserved {
					return fmt.Errorf("metadata %s names a preserved directory", rule.path)
				}
			}
		}
		if preserved {
			n.uid, n.gid = 0, 0
			continue
		}
		n.uid, n.gid = uid, gid
		if n.src >= 0 && n.src < len(sourceMeta) {
			applyFields(n, sourceMeta[n.src])
		}
		for _, rule := range shortestPrefixes(prefixes) {
			applyFields(n, rule.fields)
		}
		if exact != nil {
			applyFields(n, exact.fields)
		}
	}
	for i, rule := range rules {
		if !matched[i] {
			return fmt.Errorf("metadata %s matches no payload entry", rule.path)
		}
	}
	return nil
}

func sourceIsTree(m *manifest, src int, compat bool) bool {
	for i, n := range m.nodes {
		if n.sidecar || n.source == "" || m.zeroRoot() && i == 0 {
			continue
		}
		if !compat && n.src != src {
			continue
		}
		if n.mode.IsDir() {
			return true
		}
	}
	return false
}

func applyFields(n *node, f metaFields) {
	if f.owner != nil {
		n.uid, n.gid = f.owner.uid, f.owner.gid
	}
	if f.mode != nil {
		setNodePerm(n, *f.mode)
	}
	if n.mode.IsDir() {
		if f.dirMode != nil {
			setNodePerm(n, *f.dirMode)
		}
	} else if f.fileMode != nil {
		setNodePerm(n, *f.fileMode)
	}
	if f.xattrsSet {
		n.xattrs = dropSkippedXattrs(cloneAttrs(f.xattrs))
		if n.xattrs == nil {
			n.xattrs = map[string][]byte{}
		}
		n.xattrsSet = true
	}
}

func setNodePerm(n *node, perm uint32) {
	n.unix = n.unix&^0o7777 | perm&0o7777
	mode := n.mode &^ (os.ModePerm | os.ModeSetuid | os.ModeSetgid | os.ModeSticky)
	mode |= os.FileMode(perm & 0o777)
	if perm&0o4000 != 0 {
		mode |= os.ModeSetuid
	}
	if perm&0o2000 != 0 {
		mode |= os.ModeSetgid
	}
	if perm&0o1000 != 0 {
		mode |= os.ModeSticky
	}
	n.mode = mode
}

func cloneAttrs(in map[string][]byte) map[string][]byte {
	out := make(map[string][]byte, len(in))
	for name, value := range in {
		out[name] = append([]byte(nil), value...)
	}
	return out
}

func cleanMetaPath(p string) (string, bool, error) {
	if p == "" {
		return "", false, fmt.Errorf("metadata path is required")
	}
	if !strings.HasPrefix(p, "/") {
		return "", false, fmt.Errorf("metadata path %q must be an absolute install path", p)
	}
	for _, part := range strings.Split(p, "/") {
		if part == ".." {
			return "", false, fmt.Errorf("metadata path %q must not contain ..", p)
		}
	}
	if p == "/" {
		return "/", true, nil
	}
	prefix := strings.HasSuffix(p, "/")
	cleaned := path.Clean(p)
	if prefix {
		cleaned += "/"
	}
	return cleaned, prefix, nil
}

func metaPrefixMatch(abs, prefix string, isDir bool) bool {
	dir := strings.TrimSuffix(prefix, "/")
	if dir == "" {
		dir = "/"
	}
	if abs == dir {
		return isDir
	}
	if dir == "/" {
		return strings.HasPrefix(abs, "/")
	}
	return strings.HasPrefix(abs, dir+"/")
}

func installPath(m *manifest, name, install string) string {
	rel := strings.TrimPrefix(name, ".")
	if m.assembled {
		if rel == "" {
			return "/"
		}
		return rel
	}
	if rel == "" {
		cleaned := path.Clean(install)
		if cleaned == "" {
			return "/"
		}
		return cleaned
	}
	return path.Join(install, strings.TrimPrefix(rel, "/"))
}

func shortestPrefixes(rules []preparedRule) []preparedRule {
	out := append([]preparedRule(nil), rules...)
	for i := 0; i < len(out); i++ {
		for j := i + 1; j < len(out); j++ {
			if len(out[j].path) < len(out[i].path) {
				out[i], out[j] = out[j], out[i]
			}
		}
	}
	return out
}
