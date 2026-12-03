package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type sampleNested struct {
	Name    string        `default:"nested-default"`
	Timeout time.Duration `default:"5s"`
}

type sampleConfig struct {
	GlobalConfig `mapstructure:",squash"`
	Host         string `default:"localhost"`
	Port         int    `default:"8080"`
	Renamed      string `mapstructure:"other_name"`
	Tags         []string
	Nested       sampleNested
	NestedPtr    *sampleNested
	hidden       string //nolint:unused // checks that unexported fields are skipped
}

func Test_WriteSample(t *testing.T) {
	for _, ext := range []string{"yaml", "json", "toml"} {
		t.Run(ext, func(t *testing.T) {
			resetFlags()
			dir := t.TempDir()
			file := filepath.Join(dir, "sample."+ext)

			in := &sampleConfig{
				GlobalConfig: GlobalConfig{Verbose: true},
				Port:         9000,
				Renamed:      "renamed-value",
				Tags:         []string{"a", "b"},
				Nested:       sampleNested{Timeout: time.Minute},
			}

			require.NoError(t, WriteSample(in, file))

			// the caller's struct must not get the defaults
			assert.Equal(t, "", in.Host)
			assert.Nil(t, in.NestedPtr)

			content, err := os.ReadFile(file)
			require.NoError(t, err)
			assert.Contains(t, string(content), "other_name")
			assert.Contains(t, string(content), "1m0s")
			assert.NotContains(t, string(content), "globalconfig")
			assert.NotContains(t, string(content), "hidden")

			// the sample must be readable by ConfReader and give back the same values
			out := &sampleConfig{}
			require.NoError(t, NewConfReader("sample").WithSearchDirs(dir).Read(out))

			assert.True(t, out.Verbose)
			assert.Equal(t, "localhost", out.Host)
			assert.Equal(t, 9000, out.Port)
			assert.Equal(t, "renamed-value", out.Renamed)
			assert.Equal(t, []string{"a", "b"}, out.Tags)
			assert.Equal(t, "nested-default", out.Nested.Name)
			assert.Equal(t, time.Minute, out.Nested.Timeout)
			if assert.NotNil(t, out.NestedPtr) {
				assert.Equal(t, 5*time.Second, out.NestedPtr.Timeout)
			}
		})
	}
}

func Test_WriteSample_InvalidInput(t *testing.T) {
	file := filepath.Join(t.TempDir(), "sample.yaml")
	var nilPtr *sampleConfig
	notStruct := 5

	assert.Error(t, WriteSample(nil, file))
	assert.Error(t, WriteSample(sampleConfig{}, file))
	assert.Error(t, WriteSample(nilPtr, file))
	assert.Error(t, WriteSample(&notStruct, file))
	assert.Error(t, WriteSample(&sampleConfig{}, filepath.Join(t.TempDir(), "sample.unknown")))
}
