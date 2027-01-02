# All Commands

```shell
vfox - vfox is a tool for runtime version management.
vfox available List all available plugins
vfox add <plugin-name> [<plugin-name>...]  Add one or more registry plugins; exits non-zero if any plugin fails.
vfox add --alias <alias> <plugin-name>  Add one registry plugin under an alias.
vfox add --source <url-or-path> [--alias <alias>] [<plugin-name>]  Add a plugin from a .lua file or .zip archive.
vfox add --replace [--source <url-or-path>] [--alias <alias>] [<plugin-name>]  Replace an added plugin and keep its installed versions.
vfox add --link <dir> [<plugin-name>]  Use the plugin in a directory in place.
vfox remove <sdk-name>          Remove a plugin
vfox update [<sdk-name> | --all] Update a specified or all plugin(s)
vfox update --check <sdk-name> | --all  Show which plugins have a newer release, without updating them
vfox info <sdk-name>[@<version>] [options]  Show plugin info or SDK path with optional formatting
vfox search [--json] <sdk-name> Search available versions of a SDK
vfox latest <sdk-name>[@<request>]  Show the version that install would pick, without installing it
vfox install <sdk-name>@<version> Install the specified version of SDK
vfox uninstall <sdk-name>@<version> Uninstall the specified version of SDK
vfox prune [<sdk-name>...] [--dry-run] [-y]  Remove the installed versions that nothing vfox knows of selects
vfox lock [--json]                  Record in vfox.lock what the versions in .vfox.toml were installed from
vfox lock --check [--json]          Compare what is installed with vfox.lock
vfox link <sdk-name>@<version> <path>  Use an SDK that is already on this machine as a version (vfox link --detect <sdk-name> lets the plugin find them)
vfox alias set|list|unset           Give installed versions short names of your own
vfox doctor [<sdk-name>[@<version>]] Check vfox and the installed SDKs for problems
vfox doctor --report [--json]     Print the environment a bug report needs, then the findings
vfox use [--global --project --session] <sdk-name>[@<version>]...   Use the specified version of SDK for different scope
vfox unuse [--global --project --session] <sdk-name>   Unset the version of SDK from specified scope
vfox exec <sdk-name>[@<version>]... -- <command> [args...]   Execute a command in vfox managed environment
vfox exec <sdk-name>[@<version>] <command> [args...]         Execute a command in vfox managed environment for a single SDK
vfox exec -- <command> [args...]                             Execute a command in vfox managed environment with the configured SDKs
vfox list [--json] [<sdk-name>]     List all installed versions of SDK
vfox current [<sdk-name>]           Show the current version of SDK
vfox include-path <sdk-name>[@<version>]  Show the include directory of an SDK version, as its plugin reports it
vfox lib-path <sdk-name>[@<version>]      Show the lib directory of an SDK version, as its plugin reports it
vfox config [<key>] [<value>]       Setup, view config
vfox migrate <path>                 Move the SDK install root and set storage.sdkPath
vfox cd [--plugin] [<sdk-name>]     Launch a shell in the VFOX_HOME, SDK directory, or plugin directory
vfox upgrade                    Upgrade vfox to the latest version
vfox --version                  Show the installed vfox version
vfox -v                         Alias for vfox --version
vfox -V                         Alias for vfox --version
vfox help                      Show this help message
```
