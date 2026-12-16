package config

import (
	"encoding/json"
	"bytes"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"reflect"
	"strings"

	"github.com/fsnotify/fsnotify"
	"github.com/go-viper/mapstructure/v2"
	"github.com/pelletier/go-toml/v2"
	"github.com/pkg/errors"
	"github.com/subosito/gotenv"
	yaml "go.yaml.in/yaml/v3"
)

// configExts are the supported config file extensions, in lookup order.
var configExts = []string{"json", "toml", "yaml", "yml", "dotenv", "env"}

const maxEnvWalkDepth = 16

// findConfigFile looks for <name>.<ext> in each dir. The first regular file wins.
// It returns an empty path when nothing is found.
func findConfigFile(name string, dirs []string) string {
	for _, dir := range dirs {
		for _, ext := range configExts {
			p := filepath.Join(dir, name+"."+ext)
			if st, err := os.Stat(p); err == nil && !st.IsDir() {
				return p
			}
		}
	}
	return ""
}

// loadConfigFile reads and decodes a config file into a map with lower-case keys.
func loadConfigFile(path string) (map[string]any, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	m := map[string]any{}
	switch strings.ToLower(strings.TrimPrefix(filepath.Ext(path), ".")) {
	case "json":
		err = decodeJSON(data, &m)
	case "toml":
		err = toml.Unmarshal(data, &m)
	case "yaml", "yml":
		err = yaml.Unmarshal(data, &m)
	case "dotenv", "env":
		var env map[string]string
		env, err = gotenv.StrictParse(bytes.NewReader(data))
		for k, v := range env {
			m[k] = v
		}
	default:
		err = fmt.Errorf("unsupported config type %q", filepath.Ext(path))
	}
	if err != nil {
		return nil, errors.Wrapf(err, "failed to parse config file %s", path)
	}
	return lowerKeys(m), nil
}

// lowerKeys lower-cases map keys recursively, as config keys are case-insensitive.
func lowerKeys(m map[string]any) map[string]any {
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[strings.ToLower(k)] = lowerValue(v)
	}
	return out
}

func lowerValue(v any) any {
	switch t := v.(type) {
	case map[string]any:
		return lowerKeys(t)
	case map[any]any:
		out := make(map[string]any, len(t))
		for k, val := range t {
			out[strings.ToLower(fmt.Sprint(k))] = lowerValue(val)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, val := range t {
			out[i] = lowerValue(val)
		}
		return out
	}
	return v
}

// setPath sets value at a nested path, replacing non-map values on the way.
func setPath(m map[string]any, path []string, value any) {
	for _, p := range path[:len(path)-1] {
		next, ok := m[p].(map[string]any)
		if !ok {
			next = map[string]any{}
			m[p] = next
		}
		m = next
	}
	m[path[len(path)-1]] = value
}

// envName builds the env var name for a key path: PREFIX_A_B_C.
func envName(prefix string, path []string) string {
	name := strings.ToUpper(strings.Join(path, "_"))
	if prefix != "" {
		name = strings.ToUpper(prefix) + "_" + name
	}
	return name
}

// collectEnv walks the struct (following mapstructure tags) and returns the values of env vars
// that match its fields. Empty env vars are ignored.
func collectEnv(in any, prefix string) map[string]any {
	res := map[string]any{}
	walkEnv(reflect.ValueOf(in), nil, prefix, res, 0)
	return res
}

func walkEnv(v reflect.Value, path []string, prefix string, res map[string]any, depth int) {
	if depth > maxEnvWalkDepth {
		return
	}
	for v.IsValid() && (v.Kind() == reflect.Pointer || v.Kind() == reflect.Interface) {
		if v.IsNil() {
			if v.Kind() == reflect.Pointer {
				v = reflect.New(v.Type().Elem()).Elem()
				continue
			}
			v = reflect.Value{}
			break
		}
		v = v.Elem()
	}

	switch {
	case !v.IsValid():
		bindEnv(path, prefix, res)
	case v.Kind() == reflect.Struct:
		t := v.Type()
		for i := 0; i < t.NumField(); i++ {
			f := t.Field(i)
			if f.PkgPath != "" {
				continue // unexported
			}
			name := f.Name
			if tv, ok := f.Tag.Lookup("mapstructure"); ok {
				tagName, opts, hasOpts := strings.Cut(tv, ",")
				if hasOpts && tagName == "-" {
					continue
				}
				if hasOpts && strings.Contains(opts, "squash") {
					walkEnv(v.Field(i), path, prefix, res, depth+1)
					continue
				}
				if tagName != "" {
					name = tagName
				}
			}
			walkEnv(v.Field(i), append(path[:len(path):len(path)], name), prefix, res, depth+1)
		}
	case v.Kind() == reflect.Map:
		iter := v.MapRange()
		for iter.Next() {
			if key, ok := iter.Key().Interface().(string); ok {
				walkEnv(iter.Value(), append(path[:len(path):len(path)], key), prefix, res, depth+1)
			}
		}
	default:
		bindEnv(path, prefix, res)
	}
}

func bindEnv(path []string, prefix string, res map[string]any) {
	if len(path) == 0 {
		return
	}
	lower := make([]string, len(path))
	for i, p := range path {
		lower[i] = strings.ToLower(p)
	}
	if val := os.Getenv(envName(prefix, lower)); val != "" {
		setPath(res, lower, val)
	}
}

// mergeMaps copies src into dst recursively. Values in src win.
func mergeMaps(dst, src map[string]any) {
	for k, v := range src {
		sm, srcIsMap := v.(map[string]any)
		dm, dstIsMap := dst[k].(map[string]any)
		if srcIsMap && dstIsMap {
			mergeMaps(dm, sm)
			continue
		}
		dst[k] = v
	}
}

// stringToWeakSliceHook splits a string into a slice. An empty string gives an empty slice.
func stringToWeakSliceHook(sep string) mapstructure.DecodeHookFunc {
	return func(f reflect.Type, t reflect.Type, data any) (any, error) {
		if f.Kind() != reflect.String || t.Kind() != reflect.Slice {
			return data, nil
		}
		raw := data.(string)
		if raw == "" {
			return []string{}, nil
		}
		return strings.Split(raw, sep), nil
	}
}

func decodeInto(settings map[string]any, out any) error {
	dec, err := mapstructure.NewDecoder(&mapstructure.DecoderConfig{
		Result:           out,
		WeaklyTypedInput: true,
		DecodeHook: mapstructure.ComposeDecodeHookFunc(
			mapstructure.StringToTimeDurationHookFunc(),
			stringToWeakSliceHook(","),
		),
	})
	if err != nil {
		return err
	}
	return dec.Decode(settings)
}

// unmarshal builds the settings from file < env < overrides and decodes them into out.
func (c *ConfReader) unmarshal(out any, overrides map[string]any, explicitEnv map[string]string) error {
	dirs := c.configDirs
	if len(dirs) == 0 {
		home, err := os.UserHomeDir()
		if err != nil {
			return err
		}
		dirs = []string{home, "./"}
	}

	settings := map[string]any{}
	if file := findConfigFile(c.configName, dirs); file != "" {
		m, err := loadConfigFile(file)
		if err != nil {
			return err
		}
		settings = m
	}
	mergeMaps(settings, overrides)

	// first pass: decode file and flags so that keys of maps are known when env vars are looked up.
	// Errors are ignored here, the second pass reports them.
	_ = decodeInto(settings, out)

	env := collectEnv(out, c.envVarPrefix)
	for key, name := range explicitEnv {
		if val := os.Getenv(name); val != "" {
			setPath(env, strings.Split(key, "."), val)
		}
	}

	merged := map[string]any{}
	mergeMaps(merged, settings)
	mergeMaps(merged, env)
	mergeMaps(merged, overrides)
	return decodeInto(merged, out)
}

// watchConfigFile reloads the config with onChange when the config file changes.
// It watches the directory of the file, so replacing the file (rename) and symlink swaps
// (like Kubernetes ConfigMaps) are noticed.
func watchConfigFile(file string, onChange func()) {
	watcher, err := fsnotify.NewWatcher()
	if err != nil {
		log.Printf("failed to create config watcher: %s\n", err)
		return
	}
	file = filepath.Clean(file)
	dir := filepath.Dir(file)
	if err := watcher.Add(dir); err != nil {
		log.Printf("failed to watch config dir %s: %s\n", dir, err)
		_ = watcher.Close()
		return
	}

	realFile, _ := filepath.EvalSymlinks(file)
	go func() {
		defer func() { _ = watcher.Close() }()
		for {
			select {
			case ev, ok := <-watcher.Events:
				if !ok {
					return
				}
				current, _ := filepath.EvalSymlinks(file)
				touched := filepath.Clean(ev.Name) == file && ev.Op&(fsnotify.Write|fsnotify.Create) != 0
				if touched || (current != "" && current != realFile) {
					realFile = current
					onChange()
				} else if filepath.Clean(ev.Name) == file && ev.Op&fsnotify.Remove != 0 && current == "" {
					return
				}
			case err, ok := <-watcher.Errors:
				if !ok {
					return
				}
				log.Printf("config watcher error: %s\n", err)
			}
		}
	}()
}

func decodeJSON(data []byte, out *map[string]any) error {
	return json.Unmarshal(data, out)
}
