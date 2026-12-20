package cmd

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// pathFlags name host paths, which a manifest gives relative to itself.
var pathFlags = []string{"inputdir", "binary", "app", "output", "scripts"}

var inputFlags = []string{"inputdir", "binary", "app"}

// applyManifest sets each flag the manifest names, unless the command line
// already set it, and marks it set. Values are JSON strings, booleans or
// numbers, keyed by flag name:
//
//	{"app": "build/MyApp.app", "output": "dist/MyApp.pkg", "compression": "pbzx"}
func applyManifest(fs *flag.FlagSet, path string, set map[string]bool) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("--config: %w", err)
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var values map[string]any
	if err := dec.Decode(&values); err != nil {
		return fmt.Errorf("--config %s: %w", path, err)
	}
	if dec.More() {
		return fmt.Errorf("--config %s: trailing data after the JSON object", path)
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	base := filepath.Dir(abs)

	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	// An input on the command line replaces the manifest's input.
	cliInput := slices.ContainsFunc(inputFlags, func(f string) bool { return set[f] })
	for _, key := range keys {
		if strings.HasPrefix(key, "$") {
			continue // "$schema", "$comment" and the like
		}
		if key == "config" || fs.Lookup(key) == nil {
			return fmt.Errorf("--config %s: unknown setting %q", path, key)
		}
		var value string
		switch v := values[key].(type) {
		case string:
			value = v
			if v != "" && slices.Contains(pathFlags, key) && !filepath.IsAbs(v) {
				value = filepath.Join(base, v)
			}
		case bool:
			value = fmt.Sprint(v)
		case json.Number:
			value = v.String()
		default:
			return fmt.Errorf("--config %s: %q must be a string, boolean or number", path, key)
		}
		if set[key] || cliInput && slices.Contains(inputFlags, key) {
			continue
		}
		if err := fs.Set(key, value); err != nil {
			return fmt.Errorf("--config %s: %s: %w", path, key, err)
		}
		set[key] = true
	}
	return nil
}
