package cmd

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"crate/internal/pkg"
)

var sourceKeys = []string{"app", "inputdir", "binary", "file"}

var pathKeys = []string{"output", "scripts"}

var settingKeys = []string{
	"app", "inputdir", "binary", "file", "output", "version", "location", "binary-path",
	"scripts", "no-xattrs", "compression", "min-os-version", "postinstall-action", "auth",
	"overwrite-permissions", "relocatable", "version-checked", "bundle-overwrite", "strict-identifier",
	"owner", "metadata",
}

var sourceObjectKeys = []string{"src", "dest", "owner", "mode", "file-mode", "dir-mode", "xattrs"}

var metadataKeys = []string{"path", "owner", "mode", "file-mode", "dir-mode", "xattrs"}

type configPackage struct {
	id     string
	values map[string]any
}

type sourceItem struct {
	arg       string
	object    bool
	src, dest string
	owner     string
	mode      string
	fileMode  string
	dirMode   string
	xattrs    map[string]string
	xattrsSet bool
}

func (s sourceItem) spec() string {
	if s.arg != "" {
		return s.arg
	}
	if s.dest != "" {
		return s.dest + "==" + s.src
	}
	return s.src
}

func (s sourceItem) hasMeta() bool {
	return s.owner != "" || s.mode != "" || s.fileMode != "" || s.dirMode != "" || s.xattrsSet
}

func loadConfig(path string) ([]configPackage, string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, "", fmt.Errorf("--config: %w", err)
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var top map[string]any
	if err := dec.Decode(&top); err != nil {
		return nil, "", fmt.Errorf("--config %s: %w", path, err)
	}
	if dec.More() {
		return nil, "", fmt.Errorf("--config %s: trailing data after the JSON object", path)
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, "", err
	}
	base := filepath.Dir(abs)

	ids := make([]string, 0, len(top))
	for key := range top {
		if strings.HasPrefix(key, "$") {
			continue
		}
		ids = append(ids, key)
	}
	slices.Sort(ids)
	if len(ids) == 0 {
		return nil, "", fmt.Errorf("--config %s: no packages", path)
	}
	packages := make([]configPackage, 0, len(ids))
	for _, id := range ids {
		obj, ok := top[id].(map[string]any)
		if !ok {
			return nil, "", fmt.Errorf("--config %s: package %q must be an object", path, id)
		}
		values, err := normalizePackage(path, id, obj)
		if err != nil {
			return nil, "", err
		}
		packages = append(packages, configPackage{id: id, values: values})
	}
	return packages, base, nil
}

func normalizePackage(path, id string, obj map[string]any) (map[string]any, error) {
	values := make(map[string]any, len(obj))
	keys := make([]string, 0, len(obj))
	for key := range obj {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	for _, key := range keys {
		if strings.HasPrefix(key, "$") {
			continue
		}
		if key == "id" {
			return nil, fmt.Errorf("--config %s: package %q: nested %q is not allowed; the package id is the object key", path, id, key)
		}
		if key == "config" || key == "write" || !slices.Contains(settingKeys, key) {
			return nil, fmt.Errorf("--config %s: package %q: unknown setting %q", path, id, key)
		}
		value, err := normalizeValue(path, id, key, obj[key])
		if err != nil {
			return nil, err
		}
		values[key] = value
	}
	return values, nil
}

func normalizeValue(path, id, key string, raw any) (any, error) {
	switch v := raw.(type) {
	case string:
		return v, nil
	case bool:
		if slices.Contains(sourceKeys, key) || slices.Contains(pathKeys, key) || key == "version" || key == "location" || key == "binary-path" || key == "compression" || key == "min-os-version" || key == "postinstall-action" || key == "auth" || key == "bundle-overwrite" || key == "owner" || key == "metadata" {
			return nil, fmt.Errorf("--config %s: package %q: %q must be a string", path, id, key)
		}
		return v, nil
	case json.Number:
		return v.String(), nil
	case []any:
		if key == "metadata" {
			out := make([]any, len(v))
			for i, item := range v {
				obj, err := normalizeMetadataRule(path, id, item)
				if err != nil {
					return nil, err
				}
				out[i] = obj
			}
			return out, nil
		}
		if !slices.Contains(sourceKeys, key) {
			return nil, fmt.Errorf("--config %s: package %q: %q must be a string, boolean or number", path, id, key)
		}
		out := make([]any, len(v))
		stringsOnly := true
		for i, item := range v {
			switch item := item.(type) {
			case string:
				out[i] = item
			case map[string]any:
				stringsOnly = false
				obj, err := normalizeSourceObject(path, id, key, item)
				if err != nil {
					return nil, err
				}
				out[i] = obj
			default:
				return nil, fmt.Errorf("--config %s: package %q: %q entries must be strings or objects", path, id, key)
			}
		}
		if stringsOnly {
			strs := make([]string, len(out))
			for i, item := range out {
				strs[i] = item.(string)
			}
			return strs, nil
		}
		return out, nil
	case map[string]any:
		if slices.Contains(sourceKeys, key) {
			return normalizeSourceObject(path, id, key, v)
		}
		return nil, fmt.Errorf("--config %s: package %q: %q must be a string, boolean, number or array of strings", path, id, key)
	default:
		return nil, fmt.Errorf("--config %s: package %q: %q must be a string, boolean, number or array of strings", path, id, key)
	}
}

func normalizeSourceObject(path, id, key string, obj map[string]any) (map[string]any, error) {
	out := make(map[string]any, len(obj))
	for k, v := range obj {
		if strings.HasPrefix(k, "$") {
			continue
		}
		if !slices.Contains(sourceObjectKeys, k) {
			return nil, fmt.Errorf("--config %s: package %q: %q object has unknown key %q", path, id, key, k)
		}
		if k == "xattrs" {
			attrs, err := normalizeXattrs(path, id, v)
			if err != nil {
				return nil, err
			}
			out[k] = attrs
			continue
		}
		s, ok := v.(string)
		if !ok {
			return nil, fmt.Errorf("--config %s: package %q: %q.%s must be a string", path, id, key, k)
		}
		out[k] = s
	}
	if _, ok := out["src"]; !ok {
		return nil, fmt.Errorf("--config %s: package %q: %q object needs src", path, id, key)
	}
	return out, nil
}

func normalizeMetadataRule(path, id string, raw any) (map[string]any, error) {
	obj, ok := raw.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("--config %s: package %q: metadata entries must be objects", path, id)
	}
	out := make(map[string]any, len(obj))
	for k, v := range obj {
		if strings.HasPrefix(k, "$") {
			continue
		}
		if !slices.Contains(metadataKeys, k) {
			return nil, fmt.Errorf("--config %s: package %q: metadata object has unknown key %q", path, id, k)
		}
		if k == "xattrs" {
			attrs, err := normalizeXattrs(path, id, v)
			if err != nil {
				return nil, err
			}
			out[k] = attrs
			continue
		}
		s, ok := v.(string)
		if !ok {
			return nil, fmt.Errorf("--config %s: package %q: metadata.%s must be a string", path, id, k)
		}
		out[k] = s
	}
	if _, ok := out["path"]; !ok {
		return nil, fmt.Errorf("--config %s: package %q: metadata object needs path", path, id)
	}
	return out, nil
}

func normalizeXattrs(path, id string, raw any) (map[string]any, error) {
	obj, ok := raw.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("--config %s: package %q: xattrs must be an object", path, id)
	}
	out := make(map[string]any, len(obj))
	for name, value := range obj {
		s, ok := value.(string)
		if !ok {
			return nil, fmt.Errorf("--config %s: package %q: xattr %q must be a string", path, id, name)
		}
		out[name] = s
	}
	return out, nil
}

func resolvePackagePaths(base string, values map[string]any) map[string]any {
	out := make(map[string]any, len(values))
	for key, value := range values {
		switch v := value.(type) {
		case string:
			out[key] = resolveSettingPath(base, key, v)
		case []string:
			resolved := make([]string, len(v))
			for i, item := range v {
				resolved[i] = resolveSettingPath(base, key, item)
			}
			out[key] = resolved
		case []any:
			resolved := make([]any, len(v))
			for i, item := range v {
				resolved[i] = resolveSourceValue(base, key, item)
			}
			out[key] = resolved
		case map[string]any:
			out[key] = resolveSourceValue(base, key, v)
		default:
			out[key] = value
		}
	}
	return out
}

func resolveSourceValue(base, key string, value any) any {
	switch v := value.(type) {
	case string:
		return resolveSettingPath(base, key, v)
	case map[string]any:
		out := make(map[string]any, len(v))
		for k, item := range v {
			out[k] = item
		}
		if src, ok := out["src"].(string); ok && src != "" && !pkg.IsRemote(src) && !filepath.IsAbs(src) {
			out["src"] = filepath.Join(base, src)
		}
		return out
	default:
		return value
	}
}

func resolveSettingPath(base, key, value string) string {
	if value == "" {
		return value
	}
	if slices.Contains(sourceKeys, key) {
		return resolveSourcePath(base, value)
	}
	if slices.Contains(pathKeys, key) && !filepath.IsAbs(value) {
		return filepath.Join(base, value)
	}
	return value
}

func resolveSourcePath(base, value string) string {
	dest, src, hasDest := strings.Cut(value, "==")
	if !hasDest {
		if pkg.IsRemote(value) || filepath.IsAbs(value) {
			return value
		}
		return filepath.Join(base, value)
	}
	if src != "" && !pkg.IsRemote(src) && !filepath.IsAbs(src) {
		src = filepath.Join(base, src)
	}
	return dest + "==" + src
}

func sourceListValue(kind string, value any) ([]sourceItem, error) {
	switch v := value.(type) {
	case string:
		if v == "" {
			return nil, nil
		}
		return []sourceItem{{arg: v}}, nil
	case []string:
		out := make([]sourceItem, len(v))
		for i, item := range v {
			out[i] = sourceItem{arg: item}
		}
		return out, nil
	case []any:
		out := make([]sourceItem, len(v))
		for i, item := range v {
			parsed, err := sourceItemValue(kind, item)
			if err != nil {
				return nil, err
			}
			out[i] = parsed
		}
		return out, nil
	case map[string]any:
		item, err := sourceItemValue(kind, v)
		if err != nil {
			return nil, err
		}
		return []sourceItem{item}, nil
	default:
		return nil, fmt.Errorf("%s must be a string, object or array", kind)
	}
}

func sourceItemValue(kind string, value any) (sourceItem, error) {
	switch v := value.(type) {
	case string:
		return sourceItem{arg: v}, nil
	case map[string]any:
		item := sourceItem{object: true}
		if src, ok := v["src"].(string); ok {
			item.src = src
		}
		if dest, ok := v["dest"].(string); ok {
			item.dest = dest
		}
		if owner, ok := v["owner"].(string); ok {
			item.owner = owner
		}
		if mode, ok := v["mode"].(string); ok {
			item.mode = mode
		}
		if mode, ok := v["file-mode"].(string); ok {
			item.fileMode = mode
		}
		if mode, ok := v["dir-mode"].(string); ok {
			item.dirMode = mode
		}
		if raw, ok := v["xattrs"]; ok {
			attrs, err := xattrMap(raw)
			if err != nil {
				return sourceItem{}, err
			}
			item.xattrs, item.xattrsSet = attrs, true
		}
		if item.src == "" {
			return sourceItem{}, fmt.Errorf("%s object needs src", kind)
		}
		if kind == pkg.SourceFile && item.dest == "" {
			return sourceItem{}, fmt.Errorf("--file requires dest==src")
		}
		return item, nil
	default:
		return sourceItem{}, fmt.Errorf("%s entries must be strings or objects", kind)
	}
}

func xattrMap(raw any) (map[string]string, error) {
	switch v := raw.(type) {
	case map[string]any:
		out := make(map[string]string, len(v))
		for name, value := range v {
			s, ok := value.(string)
			if !ok {
				return nil, fmt.Errorf("xattr %q must be a string", name)
			}
			out[name] = s
		}
		return out, nil
	case map[string]string:
		return v, nil
	default:
		return nil, fmt.Errorf("xattrs must be an object")
	}
}

func metadataValue(value any) ([]pkg.MetaRule, error) {
	list, ok := value.([]any)
	if !ok {
		return nil, fmt.Errorf("metadata must be an array")
	}
	out := make([]pkg.MetaRule, len(list))
	for i, item := range list {
		obj, ok := item.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("metadata entries must be objects")
		}
		rule := pkg.MetaRule{}
		if path, ok := obj["path"].(string); ok {
			rule.Path = path
		}
		if owner, ok := obj["owner"].(string); ok {
			rule.Owner = owner
		}
		if mode, ok := obj["mode"].(string); ok {
			rule.Mode = mode
		}
		if mode, ok := obj["file-mode"].(string); ok {
			rule.FileMode = mode
		}
		if mode, ok := obj["dir-mode"].(string); ok {
			rule.DirMode = mode
		}
		if raw, ok := obj["xattrs"]; ok {
			attrs, err := xattrMap(raw)
			if err != nil {
				return nil, err
			}
			rule.Xattrs, rule.XattrsSet = attrs, true
		}
		out[i] = rule
	}
	return out, nil
}

func writeConfig(path string, packages []configPackage) error {
	top := make(map[string]any, len(packages))
	for _, pkg := range packages {
		top[pkg.id] = pkg.values
	}
	data, err := json.MarshalIndent(top, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if path == "" {
		_, err = os.Stdout.Write(data)
		return err
	}
	return os.WriteFile(path, data, 0644)
}
