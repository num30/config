package config

import (
	"encoding/base64"
	"log"
	"os"
	"reflect"
	"strings"
	"sync"

	"github.com/creasty/defaults"
	"github.com/go-playground/validator/v10"
	"github.com/pkg/errors"
	"github.com/spf13/pflag"
)

/*
	ConfReader reads configuration from config file, environment variables or command line flags.
	Flags have precedence over env vars and env vars have precedence over config file.

For example:

		type NestedConf struct {
			Foo string
		}

	  	type Config struct{
	      Nested NestedConf
	 	}

in that case flag --nested.foo will be mapped automatically
This flag could be also set by NESTED_FOO env var or by creating  config file .ukama.yaml:
nested:

	foo: bar
*/
type ConfReader struct {
	configName   string
	configDirs   []string
	envVarPrefix string
	Verbose      bool
	configStruct any
	// command line args captured by Read, reused when the config is reloaded by Watch
	args []string
}

// NewConfReader creates new instance of ConfReader
// configName is a name of config file name without extension and evn vars prefix
func NewConfReader(configName string) *ConfReader {
	return &ConfReader{
		configName:   configName,
		envVarPrefix: "",
	}
}

// Read reads config from config file, env vars or flags.
func (c *ConfReader) Read(configStruct interface{}) error {
	// copy os.Args so that reloads do not read the global (which may change) from another goroutine
	return c.read(configStruct, append([]string(nil), os.Args...))
}

func (c *ConfReader) read(configStruct interface{}, args []string) error {
	// validate the input struct
	rval := reflect.ValueOf(configStruct)
	if configStruct == nil || rval == reflect.Zero(rval.Type()) {
		return errors.New("config struct is nil")
	}

	if rval.Kind() != reflect.Ptr {
		return errors.New("config struct must be pointer")
	}

	// set default values
	if err := defaults.Set(configStruct); err != nil {
		return errors.Wrap(err, "failed to set default values")
	}

	// Bind flags
	overrides, explicitEnv := c.flagsBinding(configStruct, args)

	err := c.unmarshal(configStruct, overrides, explicitEnv)
	if err != nil {
		return errors.Wrap(err, "failed to unmarshal struct")
	}

	// validate struct
	err = validator.New().Struct(configStruct)
	if err != nil {
		return errors.Wrap(err, "validation error")
	}

	c.configStruct = configStruct
	c.args = args
	return nil
}

// flagsBinding parses command line flags. It returns the values of the flags that were set (as a nested map)
// and the env var names set by the envvar tag, keyed by the dotted field path.
func (c *ConfReader) flagsBinding(conf interface{}, args []string) (map[string]any, map[string]string) {
	overrides := map[string]any{}
	explicitEnv := map[string]string{}
	t := reflect.TypeOf(conf)
	tagsInfo := map[string]*flagInfo{}
	tagsInfo = c.dumpStruct(t, "", tagsInfo)

	var flags = pflag.NewFlagSet(args[0], pflag.ExitOnError)

	for k, v := range tagsInfo {
		switch v.Type.Kind() {
		case reflect.String:
			flags.String(v.Name, v.DefaultVal, v.Usage)

		case reflect.Bool:
			flags.Bool(v.Name, false, v.Usage)

		case reflect.Float32:
			flags.Float32(v.Name, 0, v.Usage)

		case reflect.Float64:
			flags.Float64(v.Name, 0, v.Usage)

		case reflect.Int:
			flags.Int(v.Name, 0, v.Usage)

		case reflect.Int16:
			flags.Int16(v.Name, 0, v.Usage)

		case reflect.Int32:
			flags.Int(v.Name, 0, v.Usage)

		case reflect.Int64:
			if v.Type.String() == "time.Duration" {
				flags.Duration(v.Name, 0, v.Usage)
			} else {
				flags.Int64(v.Name, 0, v.Usage)
			}

		case reflect.Int8:
			flags.Int8(v.Name, 0, v.Usage)

		case reflect.Uint:
			flags.Uint(v.Name, 0, v.Usage)
		case reflect.Uint32:
			flags.Uint(v.Name, 0, v.Usage)

		case reflect.Uint64:
			flags.Uint64(v.Name, 0, v.Usage)

		case reflect.Uint8:
			flags.Uint8(v.Name, 0, v.Usage)

		case reflect.Uint16:
			flags.Uint16(v.Name, 0, v.Usage)

		case reflect.Slice:
			switch v.Type.String() {
			case "[]string":
				flags.StringSlice(v.Name, []string{}, v.Usage)
			case "[]uint8":
				flags.BytesBase64(v.Name, []byte{}, "byte array in base64")
			}
		}

		if v.EnvVar != "" {
			explicitEnv[k] = v.EnvVar
		}
	}

	// with pflag.ExitOnError, Parse exits the process on error instead of returning it
	_ = flags.Parse(args[1:])
	for k, v := range tagsInfo {
		f := flags.Lookup(v.Name)
		if f != nil && f.Changed {
			if v.Type.Kind() == reflect.Slice {
				// byte array should be in base64
				if v.Type.String() == "[]uint8" {
					// the flag value was already decoded by pflag and String() re-encodes it, so this cannot fail
					b, _ := base64.StdEncoding.DecodeString(f.Value.String())
					setPath(overrides, strings.Split(k, "."), b)
				} else {
					setPath(overrides, strings.Split(k, "."), f.Value.(pflag.SliceValue).GetSlice())
				}

			} else {
				setPath(overrides, strings.Split(k, "."), f.Value.String())
			}
		}

	}
	return overrides, explicitEnv
}

type flagInfo struct {
	Name       string
	Type       reflect.Type
	DefaultVal string
	EnvVar     string
	Usage      string
}

func (c *ConfReader) dumpStruct(t reflect.Type, path string, res map[string]*flagInfo) map[string]*flagInfo {
	if c.Verbose {
		log.Printf("%s: %s", path, t.Name())
	}
	switch t.Kind() {
	case reflect.Ptr:
		originalValue := t.Elem()
		res = c.dumpStruct(originalValue, path, res)

	// If it is a struct we translate each field
	case reflect.Struct:
		for i := 0; i < t.NumField(); i++ {
			f := t.Field(i)

			if f.Type.Kind() != reflect.Struct &&
				f.Type.Kind() != reflect.Ptr &&
				f.Type.Kind() != reflect.Chan &&
				f.Type.Kind() != reflect.Func &&
				f.Type.Kind() != reflect.Interface &&
				f.Type.Kind() != reflect.UnsafePointer {

				// do we have flag name override ?
				flagVal := f.Tag.Get("flag")
				envVar := f.Tag.Get("envvar")
				usage := f.Tag.Get("usage")

				fieldPath := strings.TrimPrefix(strings.ToLower(path+"."+f.Name), ".")
				if flagVal != "" {
					res[fieldPath] = &flagInfo{
						Name:       flagVal,
						Type:       f.Type,
						DefaultVal: f.Tag.Get("default"),
						EnvVar:     envVar,
						Usage:      usage,
					}
				} else {
					res[fieldPath] = &flagInfo{
						Name:       fieldPath,
						Type:       f.Type,
						DefaultVal: f.Tag.Get("default"),
						EnvVar:     envVar,
						Usage:      usage,
					}
				}

			} else if f.Type.Kind() == reflect.Struct || f.Type.Kind() == reflect.Ptr {
				val := f.Tag.Get("mapstructure")
				if strings.Contains(val, "squash") {
					res = c.dumpStruct(f.Type, path, res)
				} else {
					res = c.dumpStruct(f.Type, path+"."+f.Name, res)
				}
			}
		}

	case reflect.Interface:
		// Skipping interface
	}
	return res
}

func (c *ConfReader) WithSearchDirs(s ...string) *ConfReader {
	c.configDirs = s
	return c
}

// WithPrefix sets the prefix for environment variables. It adds '_' to the end of the prefix.
// For example, if prefix is "MYAPP", then environment variable for field "Name" will be "MYAPP_NAME".
func (c *ConfReader) WithPrefix(prefix string) *ConfReader {
	c.envVarPrefix = prefix
	return c
}

// Watch watches for config changes and reloads config. This method should be called after Read() to make sure that ConfReader konws which struct to reload.
// Returns a mutex that can be used to synchronize access to the config.
// If you care about thread safety, call RLock() on the mutex while accessing the config and the RUnlock().
// This will ensure that the config is not reloaded while you are accessing it.
func (c *ConfReader) Watch() *sync.RWMutex {
	if c.configStruct == nil {
		panic("ConfReader: config struct is not set. Call Read before Watch")
	}
	rwmutex := &sync.RWMutex{}
	configStruct, args := c.configStruct, c.args

	dirs := c.configDirs
	if len(dirs) == 0 {
		home, err := os.UserHomeDir()
		if err != nil {
			log.Printf("failed to watch config: %s\n", err)
			return rwmutex
		}
		dirs = []string{home, "./"}
	}
	file := findConfigFile(c.configName, dirs)
	if file == "" {
		log.Printf("failed to watch config: config file %q not found\n", c.configName)
		return rwmutex
	}
	watchConfigFile(file, func() {
		rwmutex.Lock()
		defer rwmutex.Unlock()
		if err := c.read(configStruct, args); err != nil {
			log.Printf("failed to reload config: %s\n", err)
		}
	})
	return rwmutex
}
