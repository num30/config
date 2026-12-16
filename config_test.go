package config

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/num30/config/lib"
	"github.com/spf13/pflag"

	"github.com/stretchr/testify/assert"
)

type GlobalConfig struct {
	Verbose bool
}

type FullConfig struct {
	GlobalConfig `mapstructure:",squash"`
	App          LocalConfig
}

type LocalConfig struct {
	Id                 string `flag:"id"`
	FromEnvVar         string
	FromConfig         string
	OverriddenByEvnVar string
	OverriddenByArg    string
	EnvVarName         string `envvar:"CUSTOM_ENV_VAR"`
}

func Test_ConfigReader(t *testing.T) {
	// arrange
	resetFlags()
	valFromVar := "valFromVar"
	overriddenVar := "overriddenVar"
	fromArgVal := "fromArgValue"

	nc := &FullConfig{}
	confReader := NewConfReader("myapp").WithSearchDirs("testdata")

	os.Args = []string{"get", "--id", "10", "--verbose", "--app.overriddenbyarg", fromArgVal}

	t.Setenv("APP_FROMENVVAR", valFromVar)
	t.Setenv("APP_OVERRIDDENBYEVNVAR", overriddenVar)
	t.Setenv("CUSTOM_ENV_VAR", "valFromEnvVar")

	// act
	err := confReader.Read(nc)

	// assert
	if assert.NoError(t, err) {
		assert.Equal(t, "10", nc.App.Id)
		assert.Equal(t, true, nc.GlobalConfig.Verbose)
		assert.Equal(t, "valFromConf", nc.App.FromConfig)
		assert.Equal(t, valFromVar, nc.App.FromEnvVar)
		assert.Equal(t, fromArgVal, nc.App.OverriddenByArg)
		assert.Equal(t, "valFromEnvVar", nc.App.EnvVarName)
	}
}

// flags are static so we have to reset them before each test
func resetFlags() {
	pflag.CommandLine = pflag.NewFlagSet(os.Args[0], pflag.ExitOnError)
	os.Args = []string{"app"}
}

func Test_ReadFromFile(t *testing.T) {

	t.Run("readSuccessfully", func(t *testing.T) {
		resetFlags()
		nc := &FullConfig{}
		confReader := NewConfReader("myapp").WithSearchDirs("testdata")

		err := confReader.Read(nc)
		if assert.NoError(t, err) {
			assert.Equal(t, "valFromConf", nc.App.FromConfig)
			assert.Equal(t, true, nc.Verbose)
		}
	})

	t.Run("malformedFile", func(t *testing.T) {
		resetFlags()
		nc := &FullConfig{}
		confReader := NewConfReader("myapp-malformed").WithSearchDirs("testdata")

		err := confReader.Read(nc)
		if assert.Error(t, err, "failed to read") {
			assert.Contains(t, err.Error(), "failed to unmarshal struct")
		}
	})
}

func Test_EnvVarsNoPrefix(t *testing.T) {
	t.Run("readSuccessfully", func(t *testing.T) {
		resetFlags()
		nc := &FullConfig{}
		confReader := NewConfReader("myapp")
		t.Setenv("APP_FROMENVVAR", "valFromEnvVar")

		err := confReader.Read(nc)
		if assert.NoError(t, err) {
			assert.Equal(t, "valFromEnvVar", nc.App.FromEnvVar)
		}
	})

}

func Test_EnvVarsWithPrefix(t *testing.T) {
	resetFlags()
	nc := &FullConfig{}
	confReader := NewConfReader("myapp").WithPrefix("MYAPP")
	// the old cleanup here unset the wrong var (APP_FROMENVVAR instead of MYAPP_APP_FROMENVVAR),
	// leaking MYAPP_APP_FROMENVVAR between tests
	t.Setenv("MYAPP_APP_FROMENVVAR", "valFromEnvVar")

	err := confReader.Read(nc)
	if assert.NoError(t, err) {
		assert.Equal(t, "valFromEnvVar", nc.App.FromEnvVar)
	}
}

func Test_ReadFromJsonFile(t *testing.T) {
	resetFlags()
	nc := &FullConfig{}
	confReader := NewConfReader("myappjson")
	confReader.configDirs = []string{"testdata"}
	err := confReader.Read(nc)
	if assert.NoError(t, err) {
		assert.Equal(t, "valFromConf", nc.App.FromConfig)
		assert.Equal(t, true, nc.Verbose)
	}
}

func Test_WatchWithFile(t *testing.T) {
	resetFlags()
	nc := &FullConfig{}

	if err := os.Mkdir("testdata/tmp", 0755); err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll("testdata/tmp")

	if err := os.WriteFile("testdata/tmp/changing_file.json", []byte(`{"verbose":"true"}`), 0644); err != nil {
		t.Fatal(err)
	}

	confReader := NewConfReader("changing_file")
	confReader.configDirs = []string{"testdata/tmp"}

	t.Run("callWatchBeforeRead", func(t *testing.T) {
		assert.Panics(t, func() {
			confReader.Watch()
		})
	})

	err := confReader.Read(nc)
	if assert.NoError(t, err) {
		assert.Equal(t, true, nc.Verbose)
	}
	mutex := confReader.Watch()

	verbose := func() bool {
		mutex.RLock()
		defer mutex.RUnlock()
		return nc.Verbose
	}
	// the reload runs in another goroutine, so poll
	waitVerbose := func(want bool) bool {
		return assert.Eventually(t, func() bool { return verbose() == want }, 3*time.Second, 10*time.Millisecond)
	}

	t.Run("configChanges", func(t *testing.T) {
		err = os.WriteFile("testdata/tmp/changing_file.json", []byte(`{"verbose":"false"}`), 0644)
		if assert.NoError(t, err) {
			assert.True(t, waitVerbose(false))
		}
	})

	t.Run("configStructLock", func(t *testing.T) {
		mutex.RLock()
		err = os.WriteFile("testdata/tmp/changing_file.json", []byte(`{"verbose":"true"}`), 0644)
		assert.NoError(t, err)

		// reload is blocked while we hold the read lock
		time.Sleep(100 * time.Millisecond)
		assert.Equal(t, false, nc.Verbose)

		mutex.RUnlock()
		assert.True(t, waitVerbose(true))
	})

	t.Run("doesNotFilaIfFileDeleted", func(t *testing.T) {
		err = os.Remove("testdata/tmp/changing_file.json")
		if err != nil {
			t.Fatal(err)
		}
		time.Sleep(100 * time.Millisecond)
		assert.True(t, verbose())
	})

}

type dmParent struct {
	GlobalConfig `mapstructure:",squash"`
	Conf         dmSibling `flag:"notAllowed"`
	PtrConf      *dmSibling
	Par          float64 `flag:"par"`
	Duration     time.Duration
}

type dmSibling struct {
	Id         string `flag:"id"`
	FromEnvVar string
}

func Test_dumpStruct(t *testing.T) {
	m := map[string]*flagInfo{}
	c := &ConfReader{
		Verbose: true,
	}

	c.dumpStruct(reflect.TypeOf(dmParent{}), "", m)

	if assert.NotNil(t, m["verbose"]) {
		assert.Equal(t, "verbose", m["verbose"].Name)
		assert.Equal(t, "bool", m["verbose"].Type.String())
	}

	if assert.NotNil(t, m["conf.id"]) {
		assert.Equal(t, "id", m["conf.id"].Name)
		assert.Equal(t, "string", m["conf.id"].Type.String())
	}

	if assert.NotNil(t, m["ptrconf.id"]) {
		assert.Equal(t, "id", m["ptrconf.id"].Name)
		assert.Equal(t, "string", m["ptrconf.id"].Type.String())
	}

	if assert.NotNil(t, m["par"]) {
		assert.Equal(t, "par", m["par"].Name)
		assert.Equal(t, "float64", m["par"].Type.String())
	}

	if assert.NotNil(t, m["duration"]) {
		assert.Equal(t, "duration", m["duration"].Name)
		assert.Equal(t, "time.Duration", m["duration"].Type.String())
	}
}

type ValidationConfig struct {
	Host string `validate:"required"`
}

func Test_Validation(t *testing.T) {
	cf := &ValidationConfig{}
	reader := NewConfReader("myapp")

	t.Run("fails", func(t *testing.T) {
		resetFlags()
		err := reader.Read(cf)
		if assert.Error(t, err) {
			assert.Equal(t, "validation error: Key: 'ValidationConfig.Host' Error:Field validation for 'Host' failed on the 'required' tag", err.Error())
		}
	})

	t.Run("passes", func(t *testing.T) {
				resetFlags()
		t.Setenv("HOST", "localhost")
		err := reader.Read(cf)
		if assert.NoError(t, err) {
			assert.Equal(t, "localhost", cf.Host)
		}
	})
}

func Test_SetDefault(t *testing.T) {
	t.Run("defaultValuesSet", func(t *testing.T) {
		type DefaultVals struct {
			DB   lib.PostgresqlDb
			Test string `default:"test"`
		}

		resetFlags()
		cf := &DefaultVals{}
		reader := NewConfReader("def-vals")
		err := reader.Read(cf)
		if assert.NoError(t, err) {
			assert.Equal(t, "localhost", cf.DB.Host)
			assert.Equal(t, "test", cf.Test)
		}
	})

	t.Run("failedToSetDefault", func(t *testing.T) {
		type DefaultValsFail struct {
			Test map[string]string `default:"test"`
		}

		resetFlags()
		cf := &DefaultValsFail{}
		reader := NewConfReader("def-vals-failed")
		err := reader.Read(cf)
		if assert.Error(t, err) {
			assert.Contains(t, err.Error(), "failed to set default values")
		}

	})
}

type AllTypes struct {
	Bool     bool
	Int      int
	Int8     int8
	Int16    int16
	Int32    int32
	Int64    int64
	Uint     uint
	Uint8    uint8
	Uint16   uint16
	Uint32   uint32
	Uint64   uint64
	Float32  float32
	Float64  float64
	String   string
	Bytes    []byte
	Duration time.Duration
	Slice    []string
}

func Test_AllTypesFlags(t *testing.T) {
	resetFlags()
	cf := &AllTypes{}
	reader := NewConfReader("all-types")

	// encode to base64
	encoded := base64.StdEncoding.EncodeToString([]byte("test"))

	os.Args = []string{"myapp", "--bool", "true", "--int", "1", "--int8", "1", "--int16", "1", "--int32", "1",
		"--int64", "1", "--uint", "1", "--uint8", "1", "--uint16", "1", "--uint32", "1", "--uint64", "1",
		"--float32", "1.1", "--float64", "1.1", "--string", "test", "--bytes", encoded, "--duration", "1m",
		"--slice", "a", "--slice", "b"}
	err := reader.Read(cf)

	if assert.NoError(t, err) {
		assert.Equal(t, true, cf.Bool)
		assert.Equal(t, 1, cf.Int)
		assert.Equal(t, int8(1), cf.Int8)
		assert.Equal(t, int16(1), cf.Int16)
		assert.Equal(t, int32(1), cf.Int32)
		assert.Equal(t, int64(1), cf.Int64)
		assert.Equal(t, uint(1), cf.Uint)
		assert.Equal(t, uint8(1), cf.Uint8)
		assert.Equal(t, uint16(1), cf.Uint16)
		assert.Equal(t, uint32(1), cf.Uint32)
		assert.Equal(t, uint64(1), cf.Uint64)
		assert.Equal(t, float32(1.1), cf.Float32)
		assert.Equal(t, float64(1.1), cf.Float64)
		assert.Equal(t, "test", cf.String)
		assert.Equal(t, []byte("test"), cf.Bytes)
		assert.Equal(t, 1*time.Minute, cf.Duration)
		assert.Equal(t, []string{"a", "b"}, cf.Slice)
	}
}

type SliceConf struct {
	Slice []string
}

func Test_Slice(t *testing.T) {
	resetFlags()

	t.Run("envVar", func(t *testing.T) {
		t.Setenv("SLICE", "a,b,c")
		cfg := SliceConf{}
		reader := NewConfReader("slice")
		err := reader.Read(&cfg)
		if assert.NoError(t, err) {
			assert.Equal(t, []string{"a", "b", "c"}, cfg.Slice)
		}
	})

	t.Run("file", func(t *testing.T) {
		cfg := SliceConf{}
		reader := NewConfReader("slice").WithSearchDirs("testdata")
		err := reader.Read(&cfg)
		if assert.NoError(t, err) {
			assert.Equal(t, []string{"a", "b", "c"}, cfg.Slice)
		}
	})

	t.Run("cmdArgs", func(t *testing.T) {
		cfg := SliceConf{}
		os.Args = []string{"myapp", "--slice", "a", "--slice", "b"}
		reader := NewConfReader("slice-args")
		err := reader.Read(&cfg)
		if assert.NoError(t, err) {
			assert.Equal(t, []string{"a", "b"}, cfg.Slice)
		}
	})
}

func Test_ByteArray(t *testing.T) {
	resetFlags()
	cfg := struct {
		Bytes []byte
	}{}

	t.Run("envVar", func(t *testing.T) {
		encoded := base64.StdEncoding.EncodeToString([]byte("test"))
		os.Args = []string{"myapp", "--bytes", encoded}

		reader := NewConfReader("slice")
		err := reader.Read(&cfg)
		if assert.NoError(t, err) {
			assert.Equal(t, "test", string(cfg.Bytes))
		}
	})
}

func Test_InputStructErrors(t *testing.T) {
	resetFlags()
	confReader := NewConfReader("myapp").WithSearchDirs("testdata")

	t.Run("notAPointer", func(t *testing.T) {
		var nc FullConfig
		err := confReader.Read(nc)
		if assert.Error(t, err, "failed to read") {
			assert.Contains(t, err.Error(), "config struct must be pointer")
		}
	})

	t.Run("nil", func(t *testing.T) {
		err := confReader.Read(nil)
		if assert.Error(t, err, "failed to read") {
			assert.Contains(t, err.Error(), "config struct is nil")
		}
	})

	t.Run("zero", func(t *testing.T) {
		var nc *FullConfig
		err := confReader.Read(nc)
		if assert.Error(t, err, "failed to read") {
			assert.Contains(t, err.Error(), "config struct is nil")
		}
	})
}

func Test_HomeDirError(t *testing.T) {
	resetFlags()
	t.Setenv("HOME", "")
	err := NewConfReader("myapp").Read(&FullConfig{})
	assert.Error(t, err)
}

type ifaceConf struct {
	Name  string `usage:"the name" envvar:"IFACE_NAME" default:"x"`
	Extra any
	Ptr   *dmSibling
	Sq    *dmSibling `mapstructure:",squash"`
}

func Test_dumpStructExtra(t *testing.T) {
	t.Run("interfaceFieldSkippedAndTagsCopied", func(t *testing.T) {
		m := map[string]*flagInfo{}
		c := &ConfReader{}
		c.dumpStruct(reflect.TypeOf(ifaceConf{}), "", m)

		assert.NotContains(t, m, "extra")
		if assert.NotNil(t, m["name"]) {
			assert.Equal(t, "the name", m["name"].Usage)
			assert.Equal(t, "IFACE_NAME", m["name"].EnvVar)
			assert.Equal(t, "x", m["name"].DefaultVal)
		}
		// squashed pointer-to-struct: fields appear without the parent path
		assert.NotNil(t, m["id"])
		assert.NotNil(t, m["ptr.id"])
	})

	t.Run("topLevelInterface", func(t *testing.T) {
		m := map[string]*flagInfo{}
		c := &ConfReader{Verbose: true}
		var i any
		c.dumpStruct(reflect.TypeOf(&i).Elem(), "", m)
		assert.Empty(t, m)
	})
}

// waitFor polls until cond is true or the timeout passes.
func waitFor(cond func() bool) bool {
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return true
		}
		time.Sleep(20 * time.Millisecond)
	}
	return cond()
}

func Test_WatchReloadError(t *testing.T) {
	resetFlags()
	dir := t.TempDir()
	file := filepath.Join(dir, "reload.json")
	assert.NoError(t, os.WriteFile(file, []byte(`{"verbose":true}`), 0644))

	nc := &FullConfig{}
	r := NewConfReader("reload").WithSearchDirs(dir)
	if !assert.NoError(t, r.Read(nc)) {
		return
	}
	mutex := r.Watch()

	// malformed content: reload fails, old values must stay
	assert.NoError(t, os.WriteFile(file, []byte(`{"verbose": [`), 0644))
	time.Sleep(300 * time.Millisecond)
	mutex.RLock()
	assert.True(t, nc.Verbose)
	mutex.RUnlock()

	// a later valid change is still picked up
	assert.NoError(t, os.WriteFile(file, []byte(`{"verbose":false}`), 0644))
	assert.True(t, waitFor(func() bool {
		mutex.RLock()
		defer mutex.RUnlock()
		return !nc.Verbose
	}))
}

type precConf struct {
	Val string `envvar:"PREC_VAL" default:"fromDefault"`
}

func Test_FlagPrecedence(t *testing.T) {
	dir := t.TempDir()
	assert.NoError(t, os.WriteFile(filepath.Join(dir, "prec.yaml"), []byte("val: fromFile\n"), 0644))

	read := func(args ...string) string {
		resetFlags()
		os.Args = append([]string{"app"}, args...)
		c := &precConf{}
		assert.NoError(t, NewConfReader("prec").WithSearchDirs(dir).Read(c))
		return c.Val
	}

	t.Run("flagBeatsEnv", func(t *testing.T) {
		t.Setenv("PREC_VAL", "fromEnv")
		assert.Equal(t, "fromFlag", read("--val", "fromFlag"))
	})
	t.Run("envBeatsFile", func(t *testing.T) {
		t.Setenv("PREC_VAL", "fromEnv")
		assert.Equal(t, "fromEnv", read())
	})
	t.Run("fileBeatsDefault", func(t *testing.T) {
		assert.Equal(t, "fromFile", read())
	})
	t.Run("defaultOnly", func(t *testing.T) {
		resetFlags()
		c := &precConf{}
		assert.NoError(t, NewConfReader("prec").WithSearchDirs(t.TempDir()).Read(c))
		assert.Equal(t, "fromDefault", c.Val)
	})
}

type usageConf struct {
	Name string `usage:"name of thing" default:"dflt"`
}

func Test_FlagsUsageAndDefault(t *testing.T) {
	resetFlags()
	m := map[string]*flagInfo{}
	(&ConfReader{}).dumpStruct(reflect.TypeOf(&usageConf{}), "", m)
	if assert.NotNil(t, m["name"]) {
		assert.Equal(t, "name of thing", m["name"].Usage)
		assert.Equal(t, "dflt", m["name"].DefaultVal)
	}

	c := &usageConf{}
	assert.NoError(t, NewConfReader("nofile").WithSearchDirs(t.TempDir()).Read(c))
	assert.Equal(t, "dflt", c.Name)
}

func Test_ConfigFileNotFound(t *testing.T) {
	resetFlags()
	t.Setenv("APP_FROMENVVAR", "env")
	nc := &FullConfig{}
	err := NewConfReader("doesnotexist").WithSearchDirs(t.TempDir()).Read(nc)
	if assert.NoError(t, err) {
		assert.Equal(t, "env", nc.App.FromEnvVar)
		assert.False(t, nc.Verbose)
	}
}

type nestedPrefixConf struct {
	Db struct{ Host string }
}

func Test_EnvVarPrefixSeparator(t *testing.T) {
	t.Run("prefixAddsUnderscore", func(t *testing.T) {
		resetFlags()
		t.Setenv("PFX_DB_HOST", "h1")
		c := &nestedPrefixConf{}
		assert.NoError(t, NewConfReader("nofile").WithSearchDirs(t.TempDir()).WithPrefix("PFX").Read(c))
		assert.Equal(t, "h1", c.Db.Host)
	})
	t.Run("withoutUnderscoreIgnored", func(t *testing.T) {
		resetFlags()
		t.Setenv("PFXDB_HOST", "h2")
		c := &nestedPrefixConf{}
		assert.NoError(t, NewConfReader("nofile").WithSearchDirs(t.TempDir()).WithPrefix("PFX").Read(c))
		assert.Equal(t, "", c.Db.Host)
	})
}

type uint64UsageConf struct {
	Size uint64 `usage:"size in bytes"`
}

// the usage tag used to be passed as the flag shorthand, which panics when longer than one char
func Test_Uint64WithUsageTag(t *testing.T) {
	resetFlags()
	os.Args = []string{"app", "--size", "42"}
	c := &uint64UsageConf{}
	assert.NotPanics(t, func() {
		assert.NoError(t, NewConfReader("nofile").WithSearchDirs(t.TempDir()).Read(c))
	})
	assert.Equal(t, uint64(42), c.Size)
}

// regression test for the data race between Watch reloads and os.Args (#25):
// the reload must use the args snapshot taken at Read time, not the live global
func Test_WatchReloadUsesArgsSnapshot(t *testing.T) {
	resetFlags()
	dir := t.TempDir()
	file := filepath.Join(dir, "argsnap.json")
	assert.NoError(t, os.WriteFile(file, []byte(`{"flagval":"fromFileFlag","fileval":"v1"}`), 0644))

	type snapConf struct {
		FlagVal string
		FileVal string
	}

	os.Args = []string{"app", "--flagval", "fromFlag"}
	c := &snapConf{}
	r := NewConfReader("argsnap").WithSearchDirs(dir)
	assert.NoError(t, r.Read(c))
	assert.Equal(t, "fromFlag", c.FlagVal)

	// mutate the global args after Read; the reload below must not see this
	os.Args = []string{"app", "--unrelated", "value"}

	mutex := r.Watch()
	assert.NoError(t, os.WriteFile(file, []byte(`{"flagval":"stillFromFile","fileval":"v2"}`), 0644))

	// FileVal==v2 proves the reload ran; FlagVal==fromFlag proves it kept the Read-time flag value
	assert.True(t, waitFor(func() bool {
		mutex.RLock()
		defer mutex.RUnlock()
		return c.FileVal == "v2" && c.FlagVal == "fromFlag"
	}), "reload must use the args snapshot from Read, keeping the flag value")
}

func Test_WatchReloadPicksUpEnvVarChange(t *testing.T) {
	resetFlags()
	dir := t.TempDir()
	file := filepath.Join(dir, "envreload.json")
	assert.NoError(t, os.WriteFile(file, []byte(`{"val":"fromFile"}`), 0644))

	t.Setenv("VAL", "old")
	c := &struct{ Val string }{}
	r := NewConfReader("envreload").WithSearchDirs(dir)
	assert.NoError(t, r.Read(c))
	assert.Equal(t, "old", c.Val)

	// change the env var after Read; the file-triggered reload re-runs env binding
	t.Setenv("VAL", "new")

	mutex := r.Watch()
	assert.NoError(t, os.WriteFile(file, []byte(`{"val":"fromFile2"}`), 0644))
	assert.True(t, waitFor(func() bool {
		mutex.RLock()
		defer mutex.RUnlock()
		return c.Val == "new"
	}), "reload must re-run env binding and pick up the new value")
}

func Test_SkippedFieldKinds(t *testing.T) {
	type skippedKindsConf struct {
		Ch   chan int
		Fn   func()
		Map  map[string]string
		Name string
	}

	t.Run("dumpStructSkipsChanAndFunc", func(t *testing.T) {
		m := map[string]*flagInfo{}
		(&ConfReader{}).dumpStruct(reflect.TypeOf(skippedKindsConf{}), "", m)
		assert.NotContains(t, m, "ch")
		assert.NotContains(t, m, "fn")
		// the map is registered (it is not in the skip list), but gets no flag
		// because flagsBinding has no reflect.Map case
		if assert.Contains(t, m, "map") {
			assert.Equal(t, "map", m["map"].Name)
			assert.Equal(t, "map[string]string", m["map"].Type.String())
		}
	})

	t.Run("readLoadsMapFromFile", func(t *testing.T) {
		resetFlags()
		dir := t.TempDir()
		assert.NoError(t, os.WriteFile(filepath.Join(dir, "skipped.json"), []byte(`{"map":{"a":"b"},"name":"n"}`), 0644))

		c := &skippedKindsConf{}
		r := NewConfReader("skipped").WithSearchDirs(dir)
		assert.NotPanics(t, func() {
			assert.NoError(t, r.Read(c))
		})
		assert.Equal(t, map[string]string{"a": "b"}, c.Map)
		assert.Equal(t, "n", c.Name)
	})
}

func Test_UnsupportedSliceType(t *testing.T) {
	resetFlags()
	dir := t.TempDir()
	// no --ints on the command line: []int has no flag binding and an unknown
	// flag would hit pflag.ExitOnError and exit the test process
	assert.NoError(t, os.WriteFile(filepath.Join(dir, "intslice.json"), []byte(`{"ints":[1,2,3]}`), 0644))

	c := &struct {
		Ints []int
	}{}
	r := NewConfReader("intslice").WithSearchDirs(dir)
	assert.NoError(t, r.Read(c))
	assert.Equal(t, []int{1, 2, 3}, c.Ints)
}

func Test_DoublePointerField(t *testing.T) {
	type dpInner struct {
		Id string
	}
	type dpOuter struct {
		P **dpInner
	}

	m := map[string]*flagInfo{}
	(&ConfReader{}).dumpStruct(reflect.TypeOf(dpOuter{}), "", m)

	// Kind Ptr recurses through both pointer levels, so the inner fields appear
	// flattened under the outer field path
	assert.NotContains(t, m, "p")
	if assert.Len(t, m, 1) {
		if assert.NotNil(t, m["p.id"]) {
			assert.Equal(t, "p.id", m["p.id"].Name)
			assert.Equal(t, "string", m["p.id"].Type.String())
		}
	}
}

func Test_NestedFlagOverrideEndToEnd(t *testing.T) {
	resetFlags()
	type nestedFlagConf struct {
		App struct {
			Id string `flag:"customname"`
		}
	}

	// the flag name is overridden, but the viper key path stays app.id
	os.Args = []string{"app", "--customname", "custom-val"}
	c := &nestedFlagConf{}
	err := NewConfReader("nestedflag").WithSearchDirs(t.TempDir()).Read(c)
	if assert.NoError(t, err) {
		assert.Equal(t, "custom-val", c.App.Id)
	}
}

func Test_TomlConfigFile(t *testing.T) {
	resetFlags()
	dir := t.TempDir()
	assert.NoError(t, os.WriteFile(filepath.Join(dir, "tomlconf.toml"), []byte("val = \"fromToml\"\n"), 0644))

	c := &precConf{}
	err := NewConfReader("tomlconf").WithSearchDirs(dir).Read(c)
	if assert.NoError(t, err) {
		assert.Equal(t, "fromToml", c.Val)
	}
}

func Test_MultipleSearchDirs(t *testing.T) {
	dirWith := func(val string) string {
		dir := t.TempDir()
		assert.NoError(t, os.WriteFile(filepath.Join(dir, "multidir.json"), []byte(`{"val":"`+val+`"}`), 0644))
		return dir
	}
	read := func(dirs ...string) string {
		resetFlags()
		c := &precConf{}
		assert.NoError(t, NewConfReader("multidir").WithSearchDirs(dirs...).Read(c))
		return c.Val
	}

	t.Run("fileInBothDirsFirstWins", func(t *testing.T) {
		assert.Equal(t, "a", read(dirWith("a"), dirWith("b")))
	})

	t.Run("fileOnlyInSecondDir", func(t *testing.T) {
		assert.Equal(t, "b", read(t.TempDir(), dirWith("b")))
	})
}

// note: a []byte field cannot take a plain string from env vars or the config
// file — viper's weak-slice hook splits the string and each element fails to
// parse as uint8. What works is a comma-separated list of byte values
// (see Test_BytesFromEnvVarStringFails). base64 only applies to the --bytes
// flag, which pflag decodes itself.
func Test_AllTypesEnvVars(t *testing.T) {
	resetFlags()
	t.Setenv("BOOL", "true")
	t.Setenv("INT", "5")
	t.Setenv("INT8", "5")
	t.Setenv("INT16", "5")
	t.Setenv("INT32", "5")
	t.Setenv("INT64", "5")
	t.Setenv("UINT", "5")
	t.Setenv("UINT8", "5")
	t.Setenv("UINT16", "5")
	t.Setenv("UINT32", "5")
	t.Setenv("UINT64", "5")
	t.Setenv("FLOAT32", "1.5")
	t.Setenv("FLOAT64", "1.5")
	t.Setenv("STRING", "fromEnv")
	// comma-separated byte values, decoding to []byte("test")
	t.Setenv("BYTES", "116,101,115,116")
	t.Setenv("DURATION", "1m")
	t.Setenv("SLICE", "a,b")

	cf := &AllTypes{}
	err := NewConfReader("all-types-env").WithSearchDirs(t.TempDir()).Read(cf)
	if assert.NoError(t, err) {
		assert.Equal(t, true, cf.Bool)
		assert.Equal(t, 5, cf.Int)
		assert.Equal(t, int8(5), cf.Int8)
		assert.Equal(t, int16(5), cf.Int16)
		assert.Equal(t, int32(5), cf.Int32)
		assert.Equal(t, int64(5), cf.Int64)
		assert.Equal(t, uint(5), cf.Uint)
		assert.Equal(t, uint8(5), cf.Uint8)
		assert.Equal(t, uint16(5), cf.Uint16)
		assert.Equal(t, uint32(5), cf.Uint32)
		assert.Equal(t, uint64(5), cf.Uint64)
		assert.Equal(t, float32(1.5), cf.Float32)
		assert.Equal(t, 1.5, cf.Float64)
		assert.Equal(t, "fromEnv", cf.String)
		assert.Equal(t, []byte("test"), cf.Bytes)
		assert.Equal(t, 1*time.Minute, cf.Duration)
		assert.Equal(t, []string{"a", "b"}, cf.Slice)
	}
}

func Test_AllTypesConfigFile(t *testing.T) {
	resetFlags()
	dir := t.TempDir()
	yaml := `
bool: true
int: 5
int8: 5
int16: 5
int32: 5
int64: 5
uint: 5
uint8: 5
uint16: 5
uint32: 5
uint64: 5
float32: 1.5
float64: 1.5
string: fromFile
bytes: [116, 101, 115, 116]
duration: 1m
slice:
  - a
  - b
`
	assert.NoError(t, os.WriteFile(filepath.Join(dir, "all-types-file.yaml"), []byte(yaml), 0644))

	cf := &AllTypes{}
	err := NewConfReader("all-types-file").WithSearchDirs(dir).Read(cf)
	if assert.NoError(t, err) {
		assert.Equal(t, true, cf.Bool)
		assert.Equal(t, 5, cf.Int)
		assert.Equal(t, int8(5), cf.Int8)
		assert.Equal(t, int16(5), cf.Int16)
		assert.Equal(t, int32(5), cf.Int32)
		assert.Equal(t, int64(5), cf.Int64)
		assert.Equal(t, uint(5), cf.Uint)
		assert.Equal(t, uint8(5), cf.Uint8)
		assert.Equal(t, uint16(5), cf.Uint16)
		assert.Equal(t, uint32(5), cf.Uint32)
		assert.Equal(t, uint64(5), cf.Uint64)
		assert.Equal(t, float32(1.5), cf.Float32)
		assert.Equal(t, 1.5, cf.Float64)
		assert.Equal(t, "fromFile", cf.String)
		assert.Equal(t, []byte("test"), cf.Bytes)
		assert.Equal(t, 1*time.Minute, cf.Duration)
		assert.Equal(t, []string{"a", "b"}, cf.Slice)
	}
}

func Test_BytesFromEnvVarStringFails(t *testing.T) {
	resetFlags()
	t.Setenv("BYTES", "test")

	c := &struct {
		Bytes []byte
	}{}
	err := NewConfReader("bytes-str").WithSearchDirs(t.TempDir()).Read(c)
	if assert.Error(t, err) {
		assert.Contains(t, err.Error(), "cannot parse value as 'uint8'")
	}
}

func Test_CommaSeparatedSliceFlag(t *testing.T) {
	resetFlags()
	os.Args = []string{"app", "--slice=a,b"}

	cfg := &SliceConf{}
	err := NewConfReader("slice-comma").WithSearchDirs(t.TempDir()).Read(cfg)
	if assert.NoError(t, err) {
		assert.Equal(t, []string{"a", "b"}, cfg.Slice)
	}
}
