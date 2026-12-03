# Declarative configuration for Go  :rocket:
[![test-and-lint](https://github.com/num30/config/actions/workflows/test-and-lint.yaml/badge.svg)](https://github.com/num30/config/actions/workflows/test-and-lint.yaml)
[![codecov](https://codecov.io/gh/num30/config/branch/main/graph/badge.svg?token=YBOM7T2YUK)](https://codecov.io/gh/num30/config)
[![Go Report Card](https://goreportcard.com/badge/github.com/num30/config)](https://goreportcard.com/report/github.com/num30/config)
[![Go Reference](https://pkg.go.dev/badge/github.com/num30/config.svg)](https://pkg.go.dev/github.com/num30/config)

## Features
- declarative way of defining configuration
- reading configuration from file, environment variables or command line arguments in one lines of code
- validation 

## Example 
`config` is a package that supports reading configuration into a struct from files, environment variable and command line arguments.
All you need is to declare a config structure and call `Read` method.

``` go
package main

import (
	"fmt"

	"github.com/num30/config"
)

type Config struct {
	DB        Database `default:{}`
	DebugMode bool     `flag:"debug" usage:"enable verbose debug logging"`
}

type Database struct {
	Host     string `default:"localhost" validate:"required"`
	Password string `validate:"required" envvar:"DB_PASS"`
	DbName   string `default:"mydb"`
	Username string `default:"root"`
	Port     int    `default:"5432"`
}

func main() {
	var conf Config
	err := config.NewConfReader("myconf").Read(&conf)
	if err != nil {
		panic(err)
	}

	fmt.Printf("Config %+v", conf)
}

```
When you want to change, a DB Host of your applications you can do it in 3 ways:
1. create config `myconf.yaml` file in home directory 
``` 
db:
   host: "localhost"
```
2. set environment variable. Like `DB_HOST=localhost`
3. set command line argument. Like `--db.host=localhost`

:information_source: Refer to the [example](/examples/main.go) that illustrates how to use `ConfReader`. 

Execute  `go run examples/main.go` to run the example. 



### Install :package:
``` go
go get github.com/num30/config  
```

## Setting Configuration Values :construction_worker:

`ConfReader` merges values from all three sources in the following order:
1. File
2. Environment variables
3. Command line arguments

Setting same key in file will be overridden by environment variable and command line argument has the highest priority. 
However, you can set one key in file and other in env vars or command line args. Those will be merged. 

### Config File :memo:
#### Name
`ConfReader` will use config name property to search for a config file with that name.

#### Location
By default, config reader will search for a config file in home or in current directory. 
You can override this behavior by using `NewConfReader("myconf").WithSearchDirs("/etc/conf")` of config builder

#### Referring fields
Field names are converted from camel case starting with lower case letter. For example if it code you refer to value as `DB.DbName` then it will be converted to 
``` yaml
db:
   dbName: "mydb"
```

#### Format

Config file type could be any type supported by  [viper](https://github.com/spf13/viper#reading-config-files): JSON, TOML, YAML, HCL, INI, envfile and Java Properties files.

### Environment Variables :package:

To set a flag via environment variable, make all letters uppercase and replace '.' with '_' in path. For example: app.Server.Port -> APP_SERVER_PORT

You can set a prefix for environment variables. For example `NewConfReader("myconf").WithPrefix("MYAPP")` will search for environment variables like `MYAPP_DB_HOST`

Environment variable names could be set in the struct tag `envvar`. For example 
```
Password string `envvar:"DB_PASS"`
``` 
will use value from environment variable `DB_PASS` to configure `Password` field.

### Command Line Arguments :computer: 

To set a configuration field via command line argument you need to pass and argument prefixes wiht `--` and lowercase field name with path. Like `--db.host=localhost`
Boolean value could be set by passing only flag name like `--verbose`

You can override name for a flag by using tag `flag:"name"` on a field. For example:

``` go
type Config struct {		
	DebugMode             bool `flag:"debug"`
}
```
You can set the flag by calling `myapp --debug`


## Cobra Flag Binding :cobra:

If your CLI already declares its flags with [cobra](https://github.com/spf13/cobra), `cobrabind` fills the flags the user did not set from environment variables and a YAML config file.

``` go
package main

import (
	"time"

	"github.com/num30/config/cobrabind"
	"github.com/spf13/cobra"
)

func main() {
	var configPath string

	root := &cobra.Command{
		Use: "myapp",
		PersistentPreRunE: func(cmd *cobra.Command, _ []string) error {
			reader := cobrabind.New().
				WithPrefix("MYAPP").
				WithConfigFile("myconf.yaml")
			if cmd.Flags().Changed("config") {
				reader.WithRequiredConfigFile(configPath)
			}
			return reader.Read(cmd)
		},
	}
	root.PersistentFlags().StringVar(&configPath, "config", "", "config file")
	root.PersistentFlags().String("token", "", "API token")

	serve := &cobra.Command{Use: "serve", RunE: runServe}
	serve.Flags().Int("port", 8080, "listen port")
	serve.Flags().Duration("timeout", 5*time.Minute, "request timeout")
	root.AddCommand(serve)

	cobrabind.EnvAliases(root.PersistentFlags(), "token", "MYAPP_API_TOKEN")
	cobrabind.NoFile(root.PersistentFlags(), "token", "set $MYAPP_TOKEN instead")

	_ = root.Execute()
}
```

When you want to change the port of the `serve` command, you can do it in 3 ways:
1. create config `myconf.yaml` file
``` yaml
serve:
  port: 9090
  timeout: 10m
```
2. set environment variable. Like `MYAPP_SERVE_PORT=9090`
3. set command line argument. Like `myapp serve --port=9090`

`cobrabind.ConfReader` merges values in the same order:
1. File
2. Environment variables
3. Command line arguments

Environment variable names are `<PREFIX>_<COMMAND>[_<SUBCOMMAND>]_<FLAG>` in uppercase with `-` replaced by `_` (for example `serve --timeout` reads `MYAPP_SERVE_TIMEOUT`). A subcommand also checks its parent command names up to the top-level command, and persistent root flags use `<PREFIX>_<FLAG>`. The YAML file mirrors the command tree with one section per command and root flags at the top level. Repeatable flags (`StringSlice`, `StringArray`, etc.) take a YAML list in the file and newline-separated values in an environment variable. The entire config file is validated against the command tree on every run so unknown commands or flags return an error immediately.

## Validations :underage:
You can validate fields of you configuration struct by using `validate` tag. For example:

``` go
type Config struct {		
    Host           string `validate:"required"`
}
```

For full list of validation tag refer to [validator](https://github.com/go-playground/validator#baked-in-validations) documentation.

## FAQ

- How to set values for slice? 
    If we have struct like
    ```
    type SliceConf struct {
	    Slice []string
    }
    ```
    then we can set values for slice in the following ways:
    - environment variable
        `export SLICE="a,b"`
    - command line argument
        `myapp --slice", "a", "--slice", "b"`
    - config file
        `slice: [ "a", "b"]`

- How to set values for `map[string]string`?
    If we have struct like
    ```
    type MapConf struct {
	    Labels map[string]string
    }
    ```
    then we can set values in the following ways:
    - environment variable
        `export LABELS="a:1,b:2"`
    - command line argument
        `myapp --labels a=1,b=2`
    - config file
        ```
        labels:
          a: "1"
          b: "2"
        ```

    

##  Contributing :clap:
We love help! Contribute by forking the repo and opening a pull requests or by creating an issue.

## Credits :star:
This package is based [Viper](https://github.com/spf13/viper)
Special thanks:
- [enviper](https://github.com/iamolegga/enviper) for making environment variables work with viper
- [defaults](https://github.com/creasty/defaults) for making default values work with structures
