package config

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

type fmtConf struct {
	Name    string
	Timeout time.Duration
	DbName  string
	Nested  struct{ Port int }
	Ptr     *struct{ Host string }
	Tags    []string
}

func writeConf(t *testing.T, dir, file, content string) {
	t.Helper()
	assert.NoError(t, os.WriteFile(filepath.Join(dir, file), []byte(content), 0644))
}

func readFmt(t *testing.T, dir string) *fmtConf {
	t.Helper()
	resetFlags()
	c := &fmtConf{}
	assert.NoError(t, NewConfReader("fmt").WithSearchDirs(dir).Read(c))
	return c
}

func Test_Formats(t *testing.T) {
	cases := map[string]string{
		"fmt.toml": "name = \"n\"\ntimeout = \"2s\"\nDbName = \"db\"\ntags = [\"a\",\"b\"]\n[nested]\nport = 8080\n[ptr]\nhost = \"h\"\n",
		"fmt.yml":  "name: n\ntimeout: 2s\nDbName: db\ntags: [a, b]\nnested:\n  port: 8080\nptr:\n  host: h\n",
		"fmt.json": `{"name":"n","timeout":"2s","DbName":"db","tags":["a","b"],"nested":{"port":8080},"ptr":{"host":"h"}}`,
	}
	for file, content := range cases {
		t.Run(file, func(t *testing.T) {
			dir := t.TempDir()
			writeConf(t, dir, file, content)
			c := readFmt(t, dir)
			assert.Equal(t, "n", c.Name)
			assert.Equal(t, 2*time.Second, c.Timeout)
			assert.Equal(t, "db", c.DbName)
			assert.Equal(t, 8080, c.Nested.Port)
			if assert.NotNil(t, c.Ptr) {
				assert.Equal(t, "h", c.Ptr.Host)
			}
			assert.Equal(t, []string{"a", "b"}, c.Tags)
		})
	}
}

func Test_DotenvFile(t *testing.T) {
	dir := t.TempDir()
	writeConf(t, dir, "fmt.env", "NAME=fromenvfile\nTIMEOUT=3s\n")
	c := readFmt(t, dir)
	assert.Equal(t, "fromenvfile", c.Name)
	assert.Equal(t, 3*time.Second, c.Timeout)
}

func Test_ExtensionPrecedence(t *testing.T) {
	dir := t.TempDir()
	writeConf(t, dir, "fmt.yaml", "name: yaml\n")
	writeConf(t, dir, "fmt.json", `{"name":"json"}`)
	assert.Equal(t, "json", readFmt(t, dir).Name)
}

func Test_EnvOverridesFileAndEmptyIgnored(t *testing.T) {
	dir := t.TempDir()
	writeConf(t, dir, "fmt.yaml", "name: file\ntimeout: 1s\nnested:\n  port: 1\n")
	t.Setenv("NAME", "")
	t.Setenv("TIMEOUT", "5s")
	t.Setenv("NESTED_PORT", "99")
	t.Setenv("PTR_HOST", "envhost")
	t.Setenv("TAGS", "x,y")
	c := readFmt(t, dir)
	assert.Equal(t, "file", c.Name)
	assert.Equal(t, 5*time.Second, c.Timeout)
	assert.Equal(t, 99, c.Nested.Port)
	if assert.NotNil(t, c.Ptr) {
		assert.Equal(t, "envhost", c.Ptr.Host)
	}
	assert.Equal(t, []string{"x", "y"}, c.Tags)
}

func Test_WatchAtomicRename(t *testing.T) {
	resetFlags()
	dir := t.TempDir()
	file := filepath.Join(dir, "fmt.json")
	writeConf(t, dir, "fmt.json", `{"name":"one"}`)
	c := &fmtConf{}
	r := NewConfReader("fmt").WithSearchDirs(dir)
	assert.NoError(t, r.Read(c))
	mutex := r.Watch()

	tmp := filepath.Join(dir, "fmt.json.tmp")
	assert.NoError(t, os.WriteFile(tmp, []byte(`{"name":"two"}`), 0644))
	assert.NoError(t, os.Rename(tmp, file))
	assert.True(t, waitFor(func() bool {
		mutex.RLock()
		defer mutex.RUnlock()
		return c.Name == "two"
	}))
}

func Test_LoadConfigFileErrors(t *testing.T) {
	_, err := loadConfigFile(filepath.Join(t.TempDir(), "missing.json"))
	assert.Error(t, err)

	dir := t.TempDir()
	writeConf(t, dir, "fmt.txt", "name = n")
	_, err = loadConfigFile(filepath.Join(dir, "fmt.txt"))
	assert.ErrorContains(t, err, "unsupported config type")
}

func Test_LowerValueAnyMap(t *testing.T) {
	in := map[any]any{
		"KEY": map[any]any{"Sub": []any{map[any]any{"X": "1"}}},
	}
	out, ok := lowerValue(in).(map[string]any)
	if assert.True(t, ok) {
		sub, ok := out["key"].(map[string]any)
		if assert.True(t, ok) {
			list, ok := sub["sub"].([]any)
			if assert.True(t, ok) && assert.Len(t, list, 1) {
				nested, ok := list[0].(map[string]any)
				if assert.True(t, ok) {
					assert.Equal(t, "1", nested["x"])
				}
			}
		}
	}
}

// tagConf exercises the mapstructure tag handling in walkEnv.
type tagConf struct {
	Skipped  string `mapstructure:"-"`
	Renamed  string `mapstructure:"ren"`
	unexpred string
	Extra    any
}

func Test_CollectEnvTags(t *testing.T) {
	resetFlags()
	t.Setenv("REN", "val")
	t.Setenv("UNEXPRED", "no")
	t.Setenv("EXTRA", "x")
	c := &tagConf{}
	dir := t.TempDir()
	writeConf(t, dir, "tag.yaml", "ren: file\n")
	assert.NoError(t, NewConfReader("tag").WithSearchDirs(dir).Read(c))
	assert.Equal(t, "val", c.Renamed) // env var under the renamed key wins over the file
	assert.Empty(t, c.Skipped)        // mapstructure:"-" fields are not env-bound
	assert.Empty(t, c.unexpred)       // unexported fields are not env-bound
	assert.Equal(t, "x", c.Extra)     // nil interface fields are still env-bindable
}

func Test_BindEnvNoPath(t *testing.T) {
	assert.Empty(t, collectEnv(nil, ""))
}

func Test_CollectEnvDepthLimit(t *testing.T) {
	// A struct nested deeper than maxEnvWalkDepth must not recurse forever.
	st := reflect.TypeFor[string]()
	for range 20 {
		st = reflect.StructOf([]reflect.StructField{{Name: "N", Type: reflect.PointerTo(st)}})
	}
	assert.Empty(t, collectEnv(reflect.New(st).Interface(), ""))
}

func Test_EmptyStringBecomesEmptySlice(t *testing.T) {
	resetFlags()
	dir := t.TempDir()
	writeConf(t, dir, "fmt.yaml", "tags: \"\"\n")
	c := readFmt(t, dir)
	assert.Equal(t, []string{}, c.Tags)
}

func Test_DecodeIntoBadResult(t *testing.T) {
	assert.Error(t, decodeInto(map[string]any{}, nil))
}

func Test_WatchNoConfigFile(t *testing.T) {
	resetFlags()
	c := &fmtConf{}
	r := NewConfReader("no-such-config-anywhere")
	assert.NoError(t, r.Read(c))
	mutex := r.Watch() // falls back to $HOME and ./.; file not found must be logged, not panic
	assert.NotNil(t, mutex)
}

func Test_WatchNoHomeDir(t *testing.T) {
	resetFlags()
	c := &fmtConf{}
	r := NewConfReader("no-such-config-anywhere")
	assert.NoError(t, r.Read(c))
	t.Setenv("HOME", "")
	mutex := r.Watch() // cannot resolve the home dir; must log and return, not panic
	assert.NotNil(t, mutex)
}

func Test_WatchConfigFileMissingDir(t *testing.T) {
	watchConfigFile(filepath.Join(t.TempDir(), "gone", "cfg.json"), func() {})
}
