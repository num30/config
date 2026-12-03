package config

import (
	"reflect"
	"strings"
	"time"

	"github.com/creasty/defaults"
	"github.com/pkg/errors"
	"github.com/spf13/viper"
)

// WriteSample writes a sample config file for configStruct to filename.
// The file format comes from the file extension (yaml, yml, json, toml, ...).
// Fields keep the values already set in configStruct. Empty fields get the value from their `default` tag.
// configStruct itself is not changed.
// The keys in the file are the same keys that ConfReader reads, so the output can be used as a starting config file.
func WriteSample(configStruct any, filename string) error {
	m, err := sampleMap(configStruct)
	if err != nil {
		return err
	}

	v := viper.New()
	if err := v.MergeConfigMap(m); err != nil {
		return errors.Wrap(err, "failed to build sample config")
	}

	if err := v.WriteConfigAs(filename); err != nil {
		return errors.Wrap(err, "failed to write sample config")
	}
	return nil
}

// sampleMap turns configStruct into a nested map with the keys ConfReader expects.
func sampleMap(configStruct any) (map[string]any, error) {
	rval := reflect.ValueOf(configStruct)
	if configStruct == nil || rval.Kind() != reflect.Ptr || rval.IsNil() {
		return nil, errors.New("config struct must be a non-nil pointer")
	}
	if rval.Elem().Kind() != reflect.Struct {
		return nil, errors.New("config struct must point to a struct")
	}

	// work on a copy so defaults are not written into the caller's struct
	cp := reflect.New(rval.Elem().Type())
	cp.Elem().Set(rval.Elem())
	if err := defaults.Set(cp.Interface()); err != nil {
		return nil, errors.Wrap(err, "failed to set default values")
	}

	res := map[string]any{}
	structToMap(cp.Elem(), res)
	return res, nil
}

var durationType = reflect.TypeOf(time.Duration(0))

func structToMap(v reflect.Value, res map[string]any) {
	t := v.Type()
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if !f.IsExported() {
			continue
		}

		fv := v.Field(i)
		ft := f.Type
		if ft.Kind() == reflect.Ptr && ft.Elem().Kind() == reflect.Struct {
			ft = ft.Elem()
			if fv.IsNil() {
				// show what the struct would look like, including its defaults
				p := reflect.New(ft)
				// defaults.Set only fails for a non-pointer or non-struct, and p is a pointer to a struct
				_ = defaults.Set(p.Interface())
				fv = p.Elem()
			} else {
				fv = fv.Elem()
			}
		}

		name, squash := mapstructureKey(f)

		switch ft.Kind() {
		case reflect.Chan, reflect.Func, reflect.Interface, reflect.UnsafePointer, reflect.Ptr:
			continue
		case reflect.Struct:
			if squash {
				structToMap(fv, res)
			} else {
				nested := map[string]any{}
				structToMap(fv, nested)
				res[name] = nested
			}
		default:
			if ft == durationType {
				// write "5s" instead of nanoseconds; viper parses it back into a time.Duration
				res[name] = time.Duration(fv.Int()).String()
			} else {
				res[name] = fv.Interface()
			}
		}
	}
}

// mapstructureKey returns the config key for a field and whether the field is squashed into its parent.
func mapstructureKey(f reflect.StructField) (string, bool) {
	name := strings.ToLower(f.Name)
	tag := f.Tag.Get("mapstructure")
	if tag == "" {
		return name, false
	}
	parts := strings.Split(tag, ",")
	if parts[0] != "" {
		name = strings.ToLower(parts[0])
	}
	for _, p := range parts[1:] {
		if p == "squash" {
			return name, true
		}
	}
	return name, false
}
