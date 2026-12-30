/*
 *    Copyright 2026 Han Li and contributors
 *
 *    Licensed under the Apache License, Version 2.0 (the "License");
 *    you may not use this file except in compliance with the License.
 *    You may obtain a copy of the License at
 *
 *      http://www.apache.org/licenses/LICENSE-2.0
 *
 *    Unless required by applicable law or agreed to in writing, software
 *    distributed under the License is distributed on an "AS IS" BASIS,
 *    WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 *    See the License for the specific language governing permissions and
 *    limitations under the License.
 */

package commands

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"text/template"

	"github.com/pterm/pterm"
	"github.com/urfave/cli/v3"
	"github.com/version-fox/vfox/internal"
	"github.com/version-fox/vfox/internal/env"
	"github.com/version-fox/vfox/internal/plugin"
	"github.com/version-fox/vfox/internal/sdk"
)

var Info = &cli.Command{
	Name:          "info",
	Usage:         "Show plugin info or SDK path",
	ArgsUsage:     "<sdk>[@<version>]",
	ShellComplete: completeSdkArg(sdkArg{name: true, versions: true}),
	Action:        infoCmd,
	Category:      CategoryPlugin,
	Flags: []cli.Flag{
		&cli.StringFlag{
			Name:    "format",
			Aliases: []string{"f"},
			Usage:   "Format the output using the given Go template",
		},
		&cli.BoolFlag{
			Name:  "json",
			Usage: "Output as JSON",
		},
	},
}

const notFound = "notfound"

// versionData is what a --format template for <sdk>@<version> can use.
type versionData struct {
	Name    string
	Version string
	// Path is the directory that holds the version: the parent of Home. It is
	// kept as it always was so scripts that use it keep working.
	Path string
	// Home is the main runtime directory, the one to point JAVA_HOME and the
	// like at.
	Home string
	// Origin is "installed" for versions vfox installed and "linked" for SDKs
	// that live elsewhere and were registered with `vfox link`.
	Origin string
	// Target is where a linked version points to.
	Target string
}

// pluginData describes an added plugin: the fields of --json and the ones a
// --format template for <sdk> can use.
type pluginData struct {
	Name              string              `json:"name"`
	Version           string              `json:"version"`
	Homepage          string              `json:"homepage"`
	InstallPath       string              `json:"installPath"`
	Description       string              `json:"description"`
	License           string              `json:"license"`
	MinRuntimeVersion string              `json:"minRuntimeVersion"`
	LegacyFilenames   []string            `json:"legacyFilenames"`
	Notes             []string            `json:"notes"`
	ShadowHints       []plugin.ShadowHint `json:"shadowHints"`
	// Hooks lists the optional hooks the plugin implements.
	Hooks []string `json:"hooks"`
}

type runtimeJSON struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	Path    string `json:"path"`
}

type versionJSON struct {
	Name        string        `json:"name"`
	Version     string        `json:"version"`
	Installed   bool          `json:"installed"`
	Origin      string        `json:"origin,omitempty"`
	Target      string        `json:"target,omitempty"`
	Home        string        `json:"home,omitempty"`
	PackagePath string        `json:"packagePath,omitempty"`
	Additions   []runtimeJSON `json:"additions,omitempty"`
	Env         *envJSON      `json:"env,omitempty"`
	Receipt     *sdk.Receipt  `json:"receipt,omitempty"`
}

type envJSON struct {
	Paths     []string          `json:"paths"`
	Variables map[string]string `json:"variables"`
}

func infoCmd(ctx context.Context, cmd *cli.Command) error {
	args := cmd.Args().First()
	if cmd.Args().Len() != 1 || args == "" {
		return cli.Exit("usage: vfox info <sdk>[@<version>]", 1)
	}
	if cmd.Bool("json") {
		// The JSON goes to cmd.Writer: what plugins print as they load and run goes
		// to stderr.
		restore := redirectStdoutToStderr()
		defer restore()
	}
	manager, err := internal.NewSdkManager()
	if err != nil {
		return err
	}
	defer manager.Close()
	if cmd.Bool("json") && cmd.IsSet("format") {
		return cli.Exit("use either --format or --json", 1)
	}

	// Check if the argument is in the format <sdk>@<version>
	if strings.Contains(args, "@") {
		argArr := strings.Split(args, "@")
		if len(argArr) == 2 {
			name := strings.ToLower(argArr[0])
			version := sdk.Version(argArr[1])

			// Check for empty SDK name or version
			if name != "" && string(version) != "" {
				return infoVersion(cmd, manager, name, version)
			}
		}
	}

	// Show plugin info
	source, hooks, err := lookupPlugin(manager, args)
	if err != nil {
		return err
	}
	data := describePlugin(source, hooks)

	if cmd.IsSet("format") {
		return executeTemplate(cmd, data)
	}
	if cmd.Bool("json") {
		return writeJSON(cmd, data)
	}

	pterm.Println("Plugin Info:")
	pterm.Println("Name    ", "->", pterm.LightBlue(data.Name))
	pterm.Println("Version ", "->", pterm.LightBlue(data.Version))
	pterm.Println("Homepage", "->", pterm.LightBlue(data.Homepage))
	pterm.Println("Desc    ", "->")
	pterm.Println(pterm.LightBlue(data.Description))
	for _, line := range []struct{ label, value string }{
		{"License ", data.License},
		{"Min vfox", data.MinRuntimeVersion},
		{"Legacy  ", strings.Join(data.LegacyFilenames, " ")},
		{"Hooks   ", strings.Join(data.Hooks, " ")},
	} {
		if line.value != "" {
			pterm.Println(line.label, "->", pterm.LightBlue(line.value))
		}
	}
	source.PluginMetadata.ShowNotes()
	return nil
}

// lookupPlugin loads a plugin and finds its optional hooks. Both run plugin
// code, whose output goes to stderr to keep it out of --json and --format. The
// redirect starts before the plugin is created because plugin.RedirectStdIO,
// which io.write needs, only covers plugins created while it is in effect.
func lookupPlugin(manager *internal.Manager, name string) (*sdk.Metadata, []string, error) {
	restore := redirectStdoutToStderr()
	defer restore()

	s, err := manager.LookupSdk(name)
	if err != nil {
		return nil, nil, fmt.Errorf("%s not supported, error: %w", name, err)
	}
	return s.Metadata(), s.Hooks(), nil
}

// describePlugin gathers what info shows about a plugin. Lists the plugin does
// not declare are empty rather than nil, so that JSON has [] for them.
func describePlugin(source *sdk.Metadata, hooks []string) pluginData {
	meta := source.PluginMetadata
	return pluginData{
		Name:              meta.Name,
		Version:           meta.Version,
		Homepage:          meta.Homepage,
		InstallPath:       source.SdkInstalledPath,
		Description:       meta.Description,
		License:           meta.License,
		MinRuntimeVersion: meta.MinRuntimeVersion,
		LegacyFilenames:   append([]string{}, meta.LegacyFilenames...),
		Notes:             append([]string{}, meta.Notes...),
		ShadowHints:       append([]plugin.ShadowHint{}, meta.ShadowHints...),
		Hooks:             hooks,
	}
}

// infoVersion shows where an installed version lives and what it is.
func infoVersion(cmd *cli.Command, manager *internal.Manager, name string, version sdk.Version) error {
	// As in lookupPlugin, keep plugin output out of the result, including
	// the plain path and --format. infoCmd already redirects it for --json.
	if !cmd.Bool("json") {
		restore := redirectStdoutToStderr()
		defer restore()
	}
	sdkSource, err := manager.LookupSdk(name)
	if err != nil {
		if cmd.Bool("json") {
			return writeJSON(cmd, versionJSON{Name: name, Version: string(version)})
		}
		if cmd.IsSet("format") {
			// For template output, we still need to output something
			return executeTemplate(cmd, versionData{
				Name: name, Version: string(version), Path: notFound, Home: notFound,
			})
		}
		_, err = fmt.Fprintln(cmd.Writer, notFound)
		return err
	}
	version, err = installedVersionFor(manager, name, sdkSource, version)
	if err != nil {
		// info says notfound. The reason goes to stderr, for a script that reads stdout.
		_, _ = fmt.Fprintln(cmd.ErrWriter, err)
	}
	installation, err := sdkSource.Installation(version)

	if cmd.Bool("json") {
		var options map[string]string
		if err == nil {
			options = installation.Options()
			// Not loadToolChain: info must not write a .vfox.toml or run ParseLegacyFile.
			// A legacy version file has no options anyway.
			if chain, err := manager.RuntimeEnvContext.ReadVfoxTomlChainByScopes(env.Global, env.Session, env.Project); err == nil {
				if toolConfig, _, selected, ok := resolveInstalledToolConfig(chain, sdkSource, sdkSource.Metadata().Name); ok && selected == version {
					options = sdk.ToolOptions(toolConfig.Attr)
				}
			}
		}
		return writeJSON(cmd, describeVersion(sdkSource, name, version, installation, options, err))
	}

	data := versionData{Name: name, Version: string(version), Path: notFound, Home: notFound}
	if err == nil {
		data.Path = installation.PackagePath
		data.Home = installation.Path
		data.Origin = string(installation.Origin)
		data.Target = installation.Target
	}
	if cmd.IsSet("format") {
		return executeTemplate(cmd, data)
	}
	_, err = fmt.Fprintln(cmd.Writer, data.Path)
	return err
}

func describeVersion(s sdk.Sdk, name string, version sdk.Version, installation *sdk.Installation, options map[string]string, err error) versionJSON {
	out := versionJSON{Name: name, Version: string(version)}
	if err != nil {
		return out
	}
	out.Installed = true
	out.Origin = string(installation.Origin)
	out.Target = installation.Target
	out.Home = installation.Path
	out.PackagePath = installation.PackagePath
	out.Receipt = installation.Receipt
	for _, addition := range installation.Additions {
		out.Additions = append(out.Additions, runtimeJSON{Name: addition.Name, Version: string(addition.Version), Path: addition.Path})
	}
	if envs, envErr := s.EnvKeys(installation.RuntimePackage, options); envErr == nil {
		out.Env = &envJSON{Paths: envs.Paths.Slice(), Variables: map[string]string{}}
		for key, value := range envs.Variables {
			if value != nil {
				out.Env.Variables[key] = *value
			}
		}
	}
	return out
}

func writeJSON(cmd *cli.Command, v any) error {
	encoder := json.NewEncoder(cmd.Writer)
	encoder.SetIndent("", "  ")
	return encoder.Encode(v)
}

func executeTemplate(cmd *cli.Command, data interface{}) error {
	tmplStr := cmd.String("format")
	tmpl, err := template.New("format").Parse(tmplStr)
	if err != nil {
		return fmt.Errorf("error parsing template: %w", err)
	}
	return tmpl.Execute(cmd.Writer, data)
}
