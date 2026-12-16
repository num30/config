package config

import (
	"os"
	"path/filepath"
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
