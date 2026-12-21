package cmd

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

var sourceKeys = []string{"app", "inputdir", "binary", "file"}

var pathKeys = []string{"output", "scripts"}

var settingKeys = []string{
	"app", "inputdir", "binary", "file", "output", "version", "location", "binary-path",
	"scripts", "no-xattrs", "compression", "min-os-version", "postinstall-action", "auth",
	"overwrite-permissions", "relocatable", "version-checked", "bundle-overwrite", "strict-identifier",
}

type configPackage struct {
	id     string
	values map[string]any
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
		if slices.Contains(sourceKeys, key) || slices.Contains(pathKeys, key) || key == "version" || key == "location" || key == "binary-path" || key == "compression" || key == "min-os-version" || key == "postinstall-action" || key == "auth" || key == "bundle-overwrite" {
			return nil, fmt.Errorf("--config %s: package %q: %q must be a string", path, id, key)
		}
		return v, nil
	case json.Number:
		return v.String(), nil
	case []any:
		if !slices.Contains(sourceKeys, key) {
			return nil, fmt.Errorf("--config %s: package %q: %q must be a string, boolean or number", path, id, key)
		}
		out := make([]string, len(v))
		for i, item := range v {
			s, ok := item.(string)
			if !ok {
				return nil, fmt.Errorf("--config %s: package %q: %q entries must be strings", path, id, key)
			}
			out[i] = s
		}
		return out, nil
	default:
		return nil, fmt.Errorf("--config %s: package %q: %q must be a string, boolean, number or array of strings", path, id, key)
	}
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
		default:
			out[key] = value
		}
	}
	return out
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
		if !filepath.IsAbs(value) {
			return filepath.Join(base, value)
		}
		return value
	}
	if src != "" && !filepath.IsAbs(src) {
		src = filepath.Join(base, src)
	}
	return dest + "==" + src
}

func stringListValue(value any) []string {
	switch v := value.(type) {
	case string:
		if v == "" {
			return nil
		}
		return []string{v}
	case []string:
		return slices.Clone(v)
	default:
		return nil
	}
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
