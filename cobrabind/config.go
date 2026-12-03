// Package cobrabind fills the flags of an existing cobra command from env vars
// and a YAML file.
package cobrabind

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"go.yaml.in/yaml/v3"
)

const (
	// EnvAliasesAnnotation lists extra env var names that set a flag. They
	// rank below the scoped names.
	EnvAliasesAnnotation = "cobrabind/env-aliases"
	// NoFileAnnotation marks a flag that the config file must not set. Its
	// value is the hint for the error.
	NoFileAnnotation = "cobrabind/no-file"
)

// ConfReader reads configuration from a YAML config file and environment
// variables into the flags of an existing cobra command.
// Command-line flags take precedence over environment variables, which take
// precedence over the config file.
type ConfReader struct {
	envPrefix    string
	configFile   string
	fileRequired bool
	skipFlags    []string
}

// New creates a new ConfReader for binding cobra flags.
func New() *ConfReader {
	return &ConfReader{}
}

// WithPrefix sets the prefix for environment variables, without the trailing
// underscore. For example, "MYAPP" maps "serve --timeout" to
// "MYAPP_SERVE_TIMEOUT".
func (r *ConfReader) WithPrefix(prefix string) *ConfReader {
	r.envPrefix = prefix
	return r
}

// WithConfigFile sets an optional YAML config file path. If the file does not
// exist, Read ignores it without returning an error.
func (r *ConfReader) WithConfigFile(path string) *ConfReader {
	r.configFile = path
	r.fileRequired = false
	return r
}

// WithRequiredConfigFile sets a required YAML config file path. If the file
// does not exist, Read returns an error.
func (r *ConfReader) WithRequiredConfigFile(path string) *ConfReader {
	r.configFile = path
	r.fileRequired = true
	return r
}

// WithSkipFlags sets the flag names that are never filled from environment
// variables or the config file. When not called, "help" and "version" are
// skipped by default.
func (r *ConfReader) WithSkipFlags(names ...string) *ConfReader {
	r.skipFlags = names
	return r
}

// EnvAliases makes flag also read the given env var names, after its scoped
// names. Use it for legacy env var names. It panics if the flag does not exist.
func EnvAliases(fs *pflag.FlagSet, flag string, envs ...string) {
	if err := fs.SetAnnotation(flag, EnvAliasesAnnotation, envs); err != nil {
		panic(err)
	}
}

// NoFile keeps flag out of the config file. hint says what to use instead and
// appears in the error, for example "set $MYAPP_TOKEN instead". It panics if
// the flag does not exist.
func NoFile(fs *pflag.FlagSet, flag, hint string) {
	if err := fs.SetAnnotation(flag, NoFileAnnotation, []string{hint}); err != nil {
		panic(err)
	}
}

// Read fills every flag of cmd (its own flags and inherited ones) that the
// user did not set on the command line, first from env vars, then from the
// config file. A filled flag is marked Changed, like the same value typed on
// the command line. Read is meant to run in the command's PreRunE or
// PersistentPreRunE hook.
func (r *ConfReader) Read(cmd *cobra.Command) error {
	b := &binder{reader: r, skip: map[string]bool{}}
	skip := r.skipFlags
	if skip == nil {
		skip = []string{"help", "version"}
	}
	for _, name := range skip {
		b.skip[name] = true
	}

	var err error
	if b.file, err = b.load(cmd.Root()); err != nil {
		return err
	}
	cmd.Flags().VisitAll(func(f *pflag.Flag) {
		if err != nil || f.Changed || b.skip[f.Name] {
			return
		}
		err = b.bind(cmd, f)
	})
	return err
}

type binder struct {
	reader *ConfReader
	skip   map[string]bool
	file   *configFile
}

// configFile is a config file that passed validation.
type configFile struct {
	path   string
	values map[string]any
}

// bind sets one flag from the first env var that has a value, then from the
// config file.
func (b *binder) bind(cmd *cobra.Command, f *pflag.Flag) error {
	scope := flagScope(cmd, f)
	names := append(b.envNames(scope, f.Name), f.Annotations[EnvAliasesAnnotation]...)
	for _, name := range names {
		raw := os.Getenv(name)
		if strings.TrimSpace(raw) == "" {
			continue
		}
		values := []string{raw}
		if isRepeatable(f) {
			values = nonBlankLines(raw)
		}
		if err := setFlag(cmd, f, values); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		return nil
	}
	if b.file == nil {
		return nil
	}
	value, key, ok := b.file.lookup(scope, f.Name)
	if !ok {
		return nil
	}
	values, err := fileValues(value)
	if err == nil {
		err = setFlag(cmd, f, values)
	}
	if err != nil {
		return fmt.Errorf("%s: %s: %w", b.file.path, key, err)
	}
	return nil
}

func setFlag(cmd *cobra.Command, f *pflag.Flag, values []string) error {
	for _, v := range values {
		if err := cmd.Flags().Set(f.Name, v); err != nil {
			return err
		}
	}
	return nil
}

// flagScope returns the command path, without the root, of the command that
// declares f. A persistent flag belongs to the command that declares it, so a
// persistent root flag has an empty scope.
func flagScope(cmd *cobra.Command, f *pflag.Flag) []string {
	owner := cmd
	for c := cmd; c != nil; c = c.Parent() {
		if c.PersistentFlags().Lookup(f.Name) == f {
			owner = c
			break
		}
	}
	var scope []string
	for c := owner; c.HasParent(); c = c.Parent() {
		scope = append([]string{c.Name()}, scope...)
	}
	return scope
}

// envNames returns the env var names for a flag, from the most specific
// command path up to the top-level command. A root flag has one name.
func (b *binder) envNames(scope []string, flag string) []string {
	if len(scope) == 0 {
		return []string{b.envName(flag)}
	}
	var names []string
	for depth := len(scope); depth >= 1; depth-- {
		names = append(names, b.envName(append(slices.Clone(scope[:depth]), flag)...))
	}
	return names
}

func (b *binder) envName(parts ...string) string {
	if b.reader.envPrefix != "" {
		parts = append([]string{b.reader.envPrefix}, parts...)
	}
	return strings.ToUpper(strings.ReplaceAll(strings.Join(parts, "_"), "-", "_"))
}

// isRepeatable reports whether a flag takes one value per Set call.
func isRepeatable(f *pflag.Flag) bool {
	_, ok := f.Value.(pflag.SliceValue)
	return ok
}

func nonBlankLines(s string) []string {
	var lines []string
	for _, line := range strings.Split(s, "\n") {
		if strings.TrimSpace(line) != "" {
			lines = append(lines, strings.TrimSuffix(line, "\r"))
		}
	}
	return lines
}

// load reads and validates the config file. It returns nil when there is no
// file to read.
func (b *binder) load(root *cobra.Command) (*configFile, error) {
	path := b.reader.configFile
	if path == "" {
		return nil, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		// A file in place of a directory also means there is no config.
		if !b.reader.fileRequired && (errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR)) {
			return nil, nil
		}
		return nil, err
	}
	var values map[string]any
	if err := yaml.Unmarshal(data, &values); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if err := b.validate(path, root, nil, values); err != nil {
		return nil, err
	}
	return &configFile{path: path, values: values}, nil
}

// validate checks one section of the file against the command it belongs to,
// and every section below it. keys is the path of the section.
func (b *binder) validate(path string, cmd *cobra.Command, keys []string, section map[string]any) error {
	for _, key := range slices.Sorted(maps.Keys(section)) {
		value := section[key]
		keyPath := strings.Join(append(slices.Clone(keys), key), ".")
		fail := func(format string, args ...any) error {
			return fmt.Errorf("%s: %s: %s", path, keyPath, fmt.Sprintf(format, args...))
		}

		if sub := subcommand(cmd, key); sub != nil {
			switch v := value.(type) {
			case nil:
			case map[string]any:
				if err := b.validate(path, sub, append(slices.Clone(keys), key), v); err != nil {
					return err
				}
			default:
				return fail("want a section of flags, got %s", describeValue(value))
			}
			continue
		}

		f := cmd.LocalFlags().Lookup(key)
		if f == nil || b.skip[key] {
			if _, isSection := value.(map[string]any); isSection {
				return fail("unknown command")
			}
			return fail("unknown flag")
		}
		if value == nil {
			continue
		}
		if hint := f.Annotations[NoFileAnnotation]; len(hint) > 0 {
			return fail("not read from the file; %s", hint[0])
		}
		if _, err := fileValues(value); err != nil {
			return fail("%v", err)
		}
		if _, isList := value.([]any); isList && !isRepeatable(f) {
			return fail("want a single value, got a list")
		}
	}
	return nil
}

func subcommand(cmd *cobra.Command, name string) *cobra.Command {
	for _, sub := range cmd.Commands() {
		if sub.Name() == name {
			return sub
		}
	}
	return nil
}

// fileValues turns a YAML scalar or a list of scalars into the strings that
// Set takes.
func fileValues(value any) ([]string, error) {
	if list, ok := value.([]any); ok {
		values := make([]string, 0, len(list))
		for _, item := range list {
			s, ok := scalarString(item)
			if !ok {
				return nil, fmt.Errorf("want a list of strings, numbers, or bools, got %s in the list", describeValue(item))
			}
			values = append(values, s)
		}
		return values, nil
	}
	s, ok := scalarString(value)
	if !ok {
		return nil, fmt.Errorf("want a string, number, or bool, got %s", describeValue(value))
	}
	return []string{s}, nil
}

func scalarString(value any) (string, bool) {
	switch v := value.(type) {
	case string:
		return v, true
	case bool:
		return strconv.FormatBool(v), true
	case int:
		return strconv.Itoa(v), true
	case int64:
		return strconv.FormatInt(v, 10), true
	case uint64:
		return strconv.FormatUint(v, 10), true
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64), true
	}
	return "", false
}

func describeValue(value any) string {
	switch value.(type) {
	case map[string]any:
		return "a section"
	case []any:
		return "a list"
	case nil:
		return "an empty value"
	}
	return "a value of another type"
}

// lookup finds the value for a flag in the section of its command, then in the
// sections above it, down to the top-level command. It returns the key path
// of the value it found.
func (c *configFile) lookup(scope []string, name string) (value any, key string, ok bool) {
	for depth := len(scope); ; depth-- {
		section := c.values
		for _, part := range scope[:depth] {
			section, _ = section[part].(map[string]any)
		}
		if v := section[name]; v != nil {
			return v, strings.Join(append(slices.Clone(scope[:depth]), name), "."), true
		}
		if depth <= 1 {
			return nil, "", false
		}
	}
}
