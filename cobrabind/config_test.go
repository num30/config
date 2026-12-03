package cobrabind

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/require"
)

type testFlags struct {
	url, image, driver, token string
	timeout                   time.Duration
	interval                  time.Duration
	json                      bool
	allowHost                 []string
}

// newTestRoot builds a CLI with ConfReader.Read in the root hook.
func newTestRoot(reader func() *ConfReader) (*cobra.Command, *testFlags) {
	f := &testFlags{}
	root := &cobra.Command{
		Use:     "myapp",
		Version: "dev",
		PersistentPreRunE: func(cmd *cobra.Command, _ []string) error {
			return reader().Read(cmd)
		},
	}
	root.PersistentFlags().StringVar(&f.url, "url", "", "")
	root.PersistentFlags().StringVar(&f.token, "token", "", "")
	EnvAliases(root.PersistentFlags(), "url", "MYAPP_API_URL")
	NoFile(root.PersistentFlags(), "token", "set $MYAPP_TOKEN instead")

	run := func(*cobra.Command, []string) error { return nil }
	serve := &cobra.Command{Use: "serve", Args: cobra.ArbitraryArgs, RunE: run}
	serve.PersistentFlags().DurationVar(&f.timeout, "timeout", 5*time.Minute, "")
	serve.PersistentFlags().StringArrayVar(&f.allowHost, "allow-host", nil, "")
	serve.Flags().BoolVar(&f.json, "json", false, "")
	serve.Flags().StringVar(&f.image, "image", "", "")
	EnvAliases(serve.PersistentFlags(), "allow-host", "MYAPP_ALLOW_HOST")

	worker := &cobra.Command{Use: "worker", RunE: run}
	worker.Flags().StringVar(&f.driver, "driver", "", "")
	worker.Flags().DurationVar(&f.timeout, "timeout", time.Hour, "")
	worker.Flags().StringVar(&f.image, "image", "", "")
	serve.AddCommand(worker)

	migrate := &cobra.Command{Use: "migrate", RunE: run}
	migrate.Flags().DurationVar(&f.timeout, "timeout", 5*time.Minute, "")
	migrate.Flags().DurationVar(&f.interval, "interval", time.Second, "")
	root.AddCommand(serve, migrate)
	return root, f
}

func writeFile(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "myconf.yaml")
	require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	return path
}

func run(t *testing.T, reader *ConfReader, args ...string) (*cobra.Command, string, error) {
	t.Helper()
	root, _ := newTestRoot(func() *ConfReader { return reader })
	out := &bytes.Buffer{}
	root.SetOut(out)
	root.SetErr(&bytes.Buffer{})
	root.SetArgs(args)
	cmd, err := root.ExecuteC()
	return cmd, out.String(), err
}

func flagValue(t *testing.T, cmd *cobra.Command, name string) string {
	t.Helper()
	f := cmd.Flags().Lookup(name)
	require.NotNil(t, f, name)
	return f.Value.String()
}

func TestPrecedence(t *testing.T) {
	const file = "migrate:\n  timeout: 10m\n"
	tests := []struct {
		name string
		file string
		env  string
		args []string
		want string
	}{
		{name: "default", want: "5m0s"},
		{name: "file beats default", file: file, want: "10m0s"},
		{name: "env beats file", file: file, env: "20m", want: "20m0s"},
		{name: "flag beats env and file", file: file, env: "20m", args: []string{"--timeout", "30m"}, want: "30m0s"},
		{name: "blank env is unset", file: file, env: " \n", want: "10m0s"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("MYAPP_MIGRATE_TIMEOUT", tt.env)
			r := New().WithPrefix("MYAPP")
			if tt.file != "" {
				r.WithConfigFile(writeFile(t, tt.file))
			}
			cmd, _, err := run(t, r, append([]string{"migrate"}, tt.args...)...)
			require.NoError(t, err)
			require.Equal(t, tt.want, flagValue(t, cmd, "timeout"))
		})
	}
}

func TestFilledFlagCountsAsChanged(t *testing.T) {
	t.Setenv("MYAPP_MIGRATE_TIMEOUT", "1m")
	cmd, _, err := run(t, New().WithPrefix("MYAPP"), "migrate")
	require.NoError(t, err)
	require.True(t, cmd.Flags().Changed("timeout"))
	require.False(t, cmd.Flags().Changed("interval"))
}

func TestEmptyPrefix(t *testing.T) {
	t.Setenv("MIGRATE_TIMEOUT", "2m")
	cmd, _, err := run(t, New(), "migrate")
	require.NoError(t, err)
	require.Equal(t, "2m0s", flagValue(t, cmd, "timeout"))
}

func TestEnvLookupGoesFromSpecificToTopLevel(t *testing.T) {
	tests := []struct {
		name string
		env  map[string]string
		want string
	}{
		{name: "specific name wins", env: map[string]string{"MYAPP_SERVE_WORKER_IMAGE": "worker-img", "MYAPP_SERVE_IMAGE": "serve-img"}, want: "worker-img"},
		{name: "falls back to the top-level command", env: map[string]string{"MYAPP_SERVE_IMAGE": "serve-img"}, want: "serve-img"},
		{name: "bare name is ignored", env: map[string]string{"MYAPP_IMAGE": "bare-img"}, want: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for k, v := range tt.env {
				t.Setenv(k, v)
			}
			cmd, _, err := run(t, New().WithPrefix("MYAPP"), "serve", "worker")
			require.NoError(t, err)
			require.Equal(t, tt.want, flagValue(t, cmd, "image"))
		})
	}
}

func TestEnvNamesAreScopedByCommand(t *testing.T) {
	t.Setenv("MYAPP_MIGRATE_TIMEOUT", "7m")
	t.Setenv("MYAPP_SERVE_TIMEOUT", "30m")
	t.Setenv("MYAPP_SERVE_WORKER_DRIVER", "postgres")

	migrate, _, err := run(t, New().WithPrefix("MYAPP"), "migrate")
	require.NoError(t, err)
	require.Equal(t, "7m0s", flagValue(t, migrate, "timeout"))

	serve, _, err := run(t, New().WithPrefix("MYAPP"), "serve")
	require.NoError(t, err)
	require.Equal(t, "30m0s", flagValue(t, serve, "timeout"))

	worker, _, err := run(t, New().WithPrefix("MYAPP"), "serve", "worker")
	require.NoError(t, err)
	require.Equal(t, "postgres", flagValue(t, worker, "driver"))
}

func TestParentSectionAndEnvApplyToSubcommand(t *testing.T) {
	path := writeFile(t, `
url: http://file
serve:
  json: true
  timeout: 30m
  allow-host: [a.example.com]
  worker:
    driver: postgres
    timeout: 2h
migrate:
  timeout: 10m
`)
	r := New().WithPrefix("MYAPP").WithConfigFile(path)

	worker, _, err := run(t, r, "serve", "worker")
	require.NoError(t, err)
	require.Equal(t, "postgres", flagValue(t, worker, "driver"))
	require.Equal(t, "2h0m0s", flagValue(t, worker, "timeout"), "the subcommand section wins")
	require.Equal(t, "http://file", flagValue(t, worker, "url"), "root flags come from the top level")
	require.Equal(t, "[a.example.com]", flagValue(t, worker, "allow-host"), "the persistent flag comes from the serve section")

	t.Setenv("MYAPP_SERVE_TIMEOUT", "45m")
	worker, _, err = run(t, New().WithPrefix("MYAPP").WithConfigFile(path), "serve", "worker")
	require.NoError(t, err)
	require.Equal(t, "45m0s", flagValue(t, worker, "timeout"), "env beats the file, parent env too")
}

func TestEnvAliases(t *testing.T) {
	t.Run("alias fills the flag", func(t *testing.T) {
		t.Setenv("MYAPP_API_URL", "http://alias")
		cmd, _, err := run(t, New().WithPrefix("MYAPP"), "migrate")
		require.NoError(t, err)
		require.Equal(t, "http://alias", flagValue(t, cmd, "url"))
	})
	t.Run("scoped name beats alias", func(t *testing.T) {
		t.Setenv("MYAPP_API_URL", "http://alias")
		t.Setenv("MYAPP_URL", "http://scoped")
		cmd, _, err := run(t, New().WithPrefix("MYAPP"), "migrate")
		require.NoError(t, err)
		require.Equal(t, "http://scoped", flagValue(t, cmd, "url"))
	})
	t.Run("alias beats the file", func(t *testing.T) {
		t.Setenv("MYAPP_API_URL", "http://alias")
		path := writeFile(t, "url: http://file\n")
		cmd, _, err := run(t, New().WithPrefix("MYAPP").WithConfigFile(path), "migrate")
		require.NoError(t, err)
		require.Equal(t, "http://alias", flagValue(t, cmd, "url"))
	})
	t.Run("alias on a command flag reaches subcommands", func(t *testing.T) {
		t.Setenv("MYAPP_ALLOW_HOST", "a.example.com\nb.example.com,c.example.com")
		cmd, _, err := run(t, New().WithPrefix("MYAPP"), "serve", "worker")
		require.NoError(t, err)
		got, err := cmd.Flags().GetStringArray("allow-host")
		require.NoError(t, err)
		require.Equal(t, []string{"a.example.com", "b.example.com,c.example.com"}, got)
	})
	t.Run("panics on unknown flag", func(t *testing.T) {
		root := &cobra.Command{Use: "myapp"}
		require.Panics(t, func() {
			EnvAliases(root.PersistentFlags(), "nonexistent", "MYAPP_FOO")
		})
	})
}

func TestNoFile(t *testing.T) {
	t.Run("rejected in the file with the hint", func(t *testing.T) {
		path := writeFile(t, "token: abc\n")
		_, _, err := run(t, New().WithPrefix("MYAPP").WithConfigFile(path), "migrate")
		require.ErrorContains(t, err, path+": token: ")
		require.ErrorContains(t, err, "set $MYAPP_TOKEN instead")
	})
	t.Run("env still works", func(t *testing.T) {
		t.Setenv("MYAPP_TOKEN", "secret")
		cmd, _, err := run(t, New().WithPrefix("MYAPP"), "migrate")
		require.NoError(t, err)
		require.Equal(t, "secret", flagValue(t, cmd, "token"))
	})
	t.Run("panics on unknown flag", func(t *testing.T) {
		root := &cobra.Command{Use: "myapp"}
		require.Panics(t, func() {
			NoFile(root.PersistentFlags(), "nonexistent", "do not use")
		})
	})
}

func TestRepeatableFlags(t *testing.T) {
	t.Run("env splits on newlines", func(t *testing.T) {
		t.Setenv("MYAPP_SERVE_ALLOW_HOST", "a.example.com\n\n  \nb.example.com,c.example.com\r\n")
		cmd, _, err := run(t, New().WithPrefix("MYAPP"), "serve")
		require.NoError(t, err)
		got, err := cmd.Flags().GetStringArray("allow-host")
		require.NoError(t, err)
		require.Equal(t, []string{"a.example.com", "b.example.com,c.example.com"}, got)
	})
	t.Run("single-line env is one value", func(t *testing.T) {
		t.Setenv("MYAPP_SERVE_ALLOW_HOST", "a.example.com,b.example.com")
		cmd, _, err := run(t, New().WithPrefix("MYAPP"), "serve")
		require.NoError(t, err)
		got, err := cmd.Flags().GetStringArray("allow-host")
		require.NoError(t, err)
		require.Equal(t, []string{"a.example.com,b.example.com"}, got)
	})
	t.Run("file takes a list or one value", func(t *testing.T) {
		path := writeFile(t, "serve:\n  allow-host: [a.example.com, 'b.example.com,c.example.com']\n")
		cmd, _, err := run(t, New().WithPrefix("MYAPP").WithConfigFile(path), "serve")
		require.NoError(t, err)
		got, err := cmd.Flags().GetStringArray("allow-host")
		require.NoError(t, err)
		require.Equal(t, []string{"a.example.com", "b.example.com,c.example.com"}, got)

		path = writeFile(t, "serve:\n  allow-host: one.example.com\n")
		cmd, _, err = run(t, New().WithPrefix("MYAPP").WithConfigFile(path), "serve")
		require.NoError(t, err)
		got, err = cmd.Flags().GetStringArray("allow-host")
		require.NoError(t, err)
		require.Equal(t, []string{"one.example.com"}, got)
	})
}

func TestFileScalarsBecomeStrings(t *testing.T) {
	path := writeFile(t, "url:\nserve:\n  timeout: 30m\n  json: true\n  image: 1.5\n  allow-host:\n    - 12\n    - 18446744073709551615\n  worker:\n")
	cmd, _, err := run(t, New().WithPrefix("MYAPP").WithConfigFile(path), "serve")
	require.NoError(t, err)
	require.Equal(t, "", flagValue(t, cmd, "url"))
	require.Equal(t, "30m0s", flagValue(t, cmd, "timeout"))
	require.Equal(t, "true", flagValue(t, cmd, "json"))
	require.Equal(t, "1.5", flagValue(t, cmd, "image"))
	got, err := cmd.Flags().GetStringArray("allow-host")
	require.NoError(t, err)
	require.Equal(t, []string{"12", "18446744073709551615"}, got)

	val, ok := scalarString(int64(42))
	require.True(t, ok)
	require.Equal(t, "42", val)
}

func TestFileErrors(t *testing.T) {
	tests := []struct {
		name string
		file string
		want string
	}{
		{name: "unknown flag", file: "serve:\n  worker:\n    drivr: postgres\n", want: "serve.worker.drivr: unknown flag"},
		{name: "unknown flag in another command's section", file: "serve:\n  nope: 1\n", want: "serve.nope: unknown flag"},
		{name: "unknown top-level key", file: "urll: x\n", want: "urll: unknown flag"},
		{name: "unknown section", file: "serv:\n  timeout: 1\n", want: "serv: unknown command"},
		{name: "root flag outside the top level", file: "serve:\n  url: x\n", want: "serve.url: unknown flag"},
		{name: "skipped flag is not a key", file: "version: x\n", want: "version: unknown flag"},
		{name: "map for a flag", file: "migrate:\n  timeout:\n    a: 1\n", want: "migrate.timeout: want a string, number, or bool, got a section"},
		{name: "list for a single flag", file: "migrate:\n  timeout: [1m]\n", want: "migrate.timeout: want a single value, got a list"},
		{name: "map in a list", file: "serve:\n  allow-host: [{a: b}]\n", want: "serve.allow-host: want a list of strings, numbers, or bools, got a section in the list"},
		{name: "null in a list", file: "serve:\n  allow-host: [null]\n", want: "serve.allow-host: want a list of strings, numbers, or bools, got an empty value in the list"},
		{name: "list for a section", file: "serve: [a]\n", want: "serve: want a section of flags, got a list"},
		{name: "value for a section", file: "serve: 5\n", want: "serve: want a section of flags, got a value of another type"},
		{name: "not yaml", file: "a: [\n", want: "yaml"},
		{name: "not a mapping", file: "- a\n", want: "yaml"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := writeFile(t, tt.file)
			_, _, err := run(t, New().WithPrefix("MYAPP").WithConfigFile(path), "migrate")
			require.ErrorContains(t, err, path+": ")
			require.ErrorContains(t, err, tt.want)
		})
	}
}

func TestSkip(t *testing.T) {
	t.Run("custom skip list", func(t *testing.T) {
		t.Setenv("MYAPP_MIGRATE_INTERVAL", "9s")
		r := New().WithPrefix("MYAPP").WithSkipFlags("interval")
		cmd, _, err := run(t, r, "migrate")
		require.NoError(t, err)
		require.Equal(t, "1s", flagValue(t, cmd, "interval"))

		r.WithConfigFile(writeFile(t, "migrate:\n  interval: 9s\n"))
		_, _, err = run(t, r, "migrate")
		require.ErrorContains(t, err, "migrate.interval: unknown flag")
	})
	t.Run("help is skipped by default", func(t *testing.T) {
		t.Setenv("MYAPP_MIGRATE_HELP", "true")
		_, _, err := run(t, New().WithPrefix("MYAPP"), "migrate")
		require.NoError(t, err)
	})
}

func TestMissingFile(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "nope.yaml")
	t.Run("required is an error", func(t *testing.T) {
		_, _, err := run(t, New().WithRequiredConfigFile(missing), "migrate")
		require.ErrorContains(t, err, missing)
	})
	t.Run("optional is fine", func(t *testing.T) {
		_, _, err := run(t, New().WithConfigFile(missing), "migrate")
		require.NoError(t, err)
	})
	t.Run("a file in place of a directory is fine", func(t *testing.T) {
		notDir := writeFile(t, "")
		_, _, err := run(t, New().WithConfigFile(filepath.Join(notDir, "myconf.yaml")), "migrate")
		require.NoError(t, err)
	})
	t.Run("an empty file is fine", func(t *testing.T) {
		_, _, err := run(t, New().WithRequiredConfigFile(writeFile(t, "# nothing yet\n")), "migrate")
		require.NoError(t, err)
	})
}

func TestBadValueNamesItsSource(t *testing.T) {
	t.Run("env", func(t *testing.T) {
		t.Setenv("MYAPP_SERVE_TIMEOUT", "x")
		_, _, err := run(t, New().WithPrefix("MYAPP"), "serve")
		require.ErrorContains(t, err, "MYAPP_SERVE_TIMEOUT: ")
		require.ErrorContains(t, err, `invalid argument "x" for "--timeout" flag`)
	})
	t.Run("file", func(t *testing.T) {
		path := writeFile(t, "migrate:\n  timeout: soon\n")
		_, _, err := run(t, New().WithConfigFile(path), "migrate")
		require.ErrorContains(t, err, path+": migrate.timeout: ")
		require.ErrorContains(t, err, `"soon"`)
	})
	t.Run("a value from a parent section names that section", func(t *testing.T) {
		path := writeFile(t, "serve:\n  json: maybe\n")
		_, _, err := run(t, New().WithConfigFile(path), "serve", "worker")
		require.NoError(t, err, "json is not a worker flag")

		path = writeFile(t, "serve:\n  timeout: soon\n")
		_, _, err = run(t, New().WithConfigFile(path), "serve", "worker")
		require.ErrorContains(t, err, path+": serve.timeout: ")
	})
}

func TestInheritedFlagsAreFilled(t *testing.T) {
	t.Setenv("MYAPP_URL", "http://env")
	cmd, _, err := run(t, New().WithPrefix("MYAPP"), "serve", "worker")
	require.NoError(t, err)
	require.Equal(t, "http://env", flagValue(t, cmd, "url"))
	require.True(t, cmd.Flags().Changed("url"))
}

func TestCobraPlumbingStillWorks(t *testing.T) {
	r := New().WithPrefix("MYAPP").WithConfigFile(writeFile(t, "migrate:\n  timeout: 10m\n"))
	tests := []struct {
		args []string
		want string
	}{
		{args: []string{"help"}, want: "Usage:"},
		{args: []string{"help", "migrate"}, want: "--timeout duration"},
		{args: []string{"migrate", "--help"}, want: "--timeout duration"},
		{args: []string{"completion", "zsh"}, want: "#compdef"},
		{args: []string{"__complete", "serve", "--"}, want: "--image"},
		{args: []string{"__complete", "mig"}, want: "migrate"},
		{args: []string{"--version"}, want: "myapp version dev"},
	}
	for _, tt := range tests {
		t.Run(strings.Join(tt.args, " "), func(t *testing.T) {
			_, out, err := run(t, r, tt.args...)
			require.NoError(t, err)
			require.Contains(t, out, tt.want)
		})
	}
}
