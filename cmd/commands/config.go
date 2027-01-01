// Copyright 2026 Han Li and contributors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//   http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package commands

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"

	"github.com/urfave/cli/v3"
	"github.com/version-fox/vfox/internal"
	"github.com/version-fox/vfox/internal/config"
)

var Config = &cli.Command{
	Name:      "config",
	Usage:     "Setup, view config",
	ArgsUsage: "[<key>] [<value>]",
	Flags: []cli.Flag{
		&cli.BoolFlag{
			Name:    "list",
			Aliases: []string{"l"},
			Usage:   "list all config",
		},
		&cli.BoolFlag{
			Name:    "unset",
			Aliases: []string{"un"},
			Usage:   "remove a config from your config file",
		},
	},
	Action: configCmd,
}

func configCmd(ctx context.Context, cmd *cli.Command) error {
	args := cmd.Args()
	key := args.First()
	unset := cmd.Bool("unset")
	// A key to read, a key and a value, --unset and a key, or --list: nothing more.
	if n := args.Len(); (cmd.Bool("list") && n > 0) || (unset && n > 1) || n > 2 {
		return cli.Exit("usage: vfox config [<key> [<value>]] | --list | --unset <key>", 1)
	}
	editing := !cmd.Bool("list") && args.Len() > 0 && (unset || args.Len() > 1)

	manager, err := internal.NewSdkManager()
	if err != nil {
		if editing && errors.Is(err, config.ErrStoragePathNotAbsolute) && (unset || key == "storage.sdkPath") {
			var loadErr *config.LoadError
			if errors.As(err, &loadErr) && loadErr.Kind == "user" {
				return repairUserConfig(loadErr.Path, key, args.Get(1), unset)
			}
		}
		return err
	}
	defer manager.Close()
	runtimeEnvContext := manager.RuntimeEnvContext
	conf := reflect.ValueOf(runtimeEnvContext.UserConfig)

	if cmd.Bool("list") {
		configList("", conf)
		return nil
	}

	if args.Len() == 0 {
		return cli.ShowSubcommandHelp(cmd)
	}

	if !unset && args.Len() == 1 {
		limit := -1
		if strings.HasPrefix(key, "aliases.") {
			// In aliases.<sdk>.<alias>, only the alias can contain dots.
			limit = 3
		}
		return configGet(conf, key, strings.SplitN(key, ".", limit))
	}

	// What is listed and read above is the merged config. What is written is
	// the user's own file, and in it only the key that is set or unset: the
	// merged config holds the defaults and the shared values too, and writing
	// them would turn them into the user's own.
	return editConfigFile(runtimeEnvContext.PathMeta.User.Config, key, args.Get(1), unset)
}

// editConfigFile changes one key in the user's own config file.
func editConfigFile(path, key, value string, unset bool) error {
	lock, err := config.LockFile(path)
	if err != nil {
		return err
	}
	defer func() { _ = lock.Close() }()
	file, err := config.LoadFile(path)
	if err != nil {
		return err
	}
	if unset {
		removed, err := file.Unset(key)
		if err != nil {
			return err
		}
		if !removed {
			return nil // the file does not have the key, so there is nothing to remove
		}
	} else if err := file.Set(key, value); err != nil {
		return err
	}
	return file.Save()
}

// repairUserConfig lets `vfox config` edit a file whose relative
// storage.sdkPath keeps the merged config from loading. Path is the user
// config that the loader reported; a shared config is never edited here.
func repairUserConfig(path, key, value string, unset bool) error {
	if err := editConfigFile(path, key, value, unset); err != nil {
		return err
	}
	if _, err := config.NewConfigWithPath(path); err != nil {
		return &config.LoadError{Kind: "user", Path: path, Err: err}
	}
	return nil
}

func configList(prefix string, v reflect.Value) {
	if v.Kind() == reflect.Pointer {
		v = v.Elem()
	}

	for i := 0; i < v.NumField(); i++ {
		key := v.Type().Field(i).Tag.Get("yaml")
		value := v.Field(i)
		if (value.Kind() == reflect.Pointer && value.Elem().Kind() == reflect.Struct) || value.Kind() == reflect.Struct {
			configList(prefix+key+".", value)
		} else {
			fmt.Printf(prefix+key+" = %v\n", value.Interface())
		}
	}
}

func configGet(v reflect.Value, key string, keys []string) error {
	for _, name := range keys {
		if v.Kind() == reflect.Pointer {
			v = v.Elem()
		}
		switch {
		case v.Kind() == reflect.Struct:
			found := false
			for i := 0; i < v.NumField(); i++ {
				if v.Type().Field(i).Tag.Get("yaml") == name {
					v = v.Field(i)
					found = true
					break
				}
			}
			if !found {
				return fmt.Errorf("unknown config key: %s", key)
			}
		case v.Kind() == reflect.Map && v.Type().Key().Kind() == reflect.String:
			// The aliases are a table: aliases.<sdk>.<alias>.
			v = v.MapIndex(reflect.ValueOf(name).Convert(v.Type().Key()))
			if !v.IsValid() {
				return fmt.Errorf("unknown config key: %s", key)
			}
		default:
			// A setting has no keys below it.
			return fmt.Errorf("unknown config key: %s", key)
		}
	}
	if (v.Kind() == reflect.Pointer && v.Elem().Kind() == reflect.Struct) || v.Kind() == reflect.Struct {
		configList(strings.Join(keys, ".")+".", v)
	} else {
		fmt.Printf("%v\n", v.Interface())
	}
	return nil
}
