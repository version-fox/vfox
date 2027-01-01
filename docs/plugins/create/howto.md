# Create a Plugin

## What's in the plugin?

The directory structure is as follows:

```shell
    .
    ├── README.md
    ├── LICENSE
    └── hooks
        └── available.lua
        └── env_keys.lua
        └── post_install.lua
        └── pre_install.lua
        ....
    └── lib
        └── xxx.lua
        └── xxx.lua
        └── xxx.lua
    └── metadata.lua

```

- `hooks` directory is used to store the plugin's hook functions. **One hook function corresponds to one `.lua` file.**
- `lib` directory is used to store the Lua modules the plugin depends on. `vfox` does not run these files by itself: a hook loads one with `require("name")`, and `require("a.b")` loads `a/b.lua`. `hooks` is searched before `lib`, so `hooks/name.lua` hides `lib/name.lua`. **A file in any other directory is not found by `require` unless the plugin adds that directory to `package.path`.** A plugin that uses `main.lua` instead of `metadata.lua` and `hooks` has only its own directory on the search path, so it loads `lib/name.lua` with `require("lib.name")`.
- `metadata.lua` Plugin metadata information. Used to describe the basic information of the plugin, such as the plugin name, version, etc. It sets fields of the `PLUGIN` table. `vfox` reads `name` (required), `version`, `description`, `homepage`, `license`, `notes`, `minRuntimeVersion` (a plugin that needs a newer `vfox` is refused), `updateUrl` and `manifestUrl` (where `vfox update` looks), `legacyFilenames`, [`shadowHints`](#shadowhints), [`depends`](#depends) and [`canSkipInstallerCleanup`](#skip-the-installer-cleanup). Any other field, such as a misspelled name, is ignored without a warning.
- `README.md` Plugin documentation.
- `LICENSE` Plugin license.
-

::: warning Plugin template
To facilitate the development of plugins, we provide a plugin template that you can use directly [vfox-plugin-template](https://github.com/version-fox/vfox-plugin-template) to develop a plugin.
:::

## Hooks Overview

The full list of hooks callable from vfox.

| Hook                                            | **Required** | Description                                                                     |
| :---------------------------------------------- | :----------- | :------------------------------------------------------------------------------ |
| [hooks/available.lua](#available)               | ✅           | List all available versions                                                     |
| [hooks/pre_install.lua](#preinstall)            | ✅           | Parse version and return pre-installation information                           |
| [hooks/env_keys.lua](#envkeys)                  | ✅           | Configure environment variables                                                 |
| [hooks/post_install.lua](#postinstall)          | ❌           | Execute additional operations after install, such as compiling source code, etc |
| [hooks/pre_use.lua](#preuse)                    | ❌           | An opportunity to change the version before using it                            |
| [hooks/parse_legacy_file.lua](#parselegacyfile) | ❌           | Custom parser for legacy version files                                          |
| [hooks/pre_uninstall.lua](#preuninstall)        | ❌           | Perform some operations before uninstalling targeted version                    |
| [hooks/post_migrate.lua](#postmigrate) <Badge type="tip" text=">= 1.1.2" vertical="middle" /> | ❌ | Repair paths embedded in moved SDK installations |
| [hooks/fingerprint.lua](#fingerprint)           | ❌           | Report the facts that identify an installation, so changes made to it show up   |
| [hooks/detect.lua](#detect)                     | ❌           | Find SDKs on this machine that `vfox` did not install, for `vfox link --detect` |
| [hooks/paths.lua](#paths)                       | ❌           | Report the directories of an installed SDK, for `vfox include-path` and `vfox lib-path` |

Every hook can read the current vfox runtime information from the global `RUNTIME` table: `RUNTIME.osType`,
`RUNTIME.archType`, `RUNTIME.version`, and `RUNTIME.pluginDirPath`. The `ctx` tables below contain only the
values specific to each hook.

`RUNTIME.osType` and `RUNTIME.archType` are Go's `GOOS` and `GOARCH` names, such as `linux` and `amd64`, and `RUNTIME.version` is the version of `vfox`. `RUNTIME.pluginDirPath` is the plugin's own directory: `$VFOX_HOME/plugin/<name>` (`~/.vfox/plugin/<name>` by default), or the directory given to `vfox plugin run` and `vfox plugin test`. It does not say where SDKs are installed, since `storage.sdkPath` can move them elsewhere; `PostInstall` gets the paths of an installation in `ctx.rootPath` and `ctx.sdkInfo`.

On Linux, `RUNTIME.envType` gives `"gnu"` or `"musl"` when vfox recognizes the interpreter of the host shell
(or `/usr/bin/env` if the shell has none). On other systems, on older vfox, or when detection fails it is `nil`.
Read the field directly: the host is probed only on first access, so `pairs(RUNTIME)` does not enumerate the
field before a successful lookup. Keep any plugin-specific override ahead of this check.

`RUNTIME.githubBaseUrl` and `RUNTIME.githubApiBaseUrl` are the GitHub web and API bases that the user's
[`github.baseUrl`](../../guides/configuration.md#plugin-registry-address) selects, `https://github.com` and
`https://api.github.com` when it is unset (also in `vfox plugin test` and `vfox plugin run`, which read no user
configuration). A plugin that builds its own GitHub URLs can use them to follow the user's mirror. vfox 1.1.1 and
earlier do not set them, so keep a default:

```lua
local api = RUNTIME.githubApiBaseUrl or "https://api.github.com"
```

::: warning Closures after a caught error in vfox 1.1.1 and earlier
In vfox 1.1.1 and earlier, when `pcall` catches an error, every function that is still running loses the link to the
closures it created earlier: a closure and its function no longer share their local variables, and neither sees what the
other assigns afterwards. This also happens when a helper or a required module catches the error. The cause is a
[bug](https://github.com/yuin/gopher-lua/issues/448) of the Lua library `vfox` uses. Later versions of `vfox` keep them
connected, as Lua 5.1 does.

If your plugin supports these versions, keep the shared value in a table field, or pass it to the closure as an
argument:

```lua
local found = false
local state = { found = false }
local function wrong() return found end
local function right() return state.found end

pcall(error, "caught")

found = true
state.found = true
print(wrong(), right()) --- false true in vfox 1.1.1, true true in later versions
```

:::

## Reporting a failure

Some failures are not bugs in the plugin but answers for the user: a version has no build for this machine, or the
install path has a character that the build cannot accept. To refuse with only a message, raise a table with a string
`message`:

```lua
error({ message = "alpha does not publish 1.2.3 for linux/arm64" })
```

| The hook raises                                     | `vfox` prints                                                                 |
| :-------------------------------------------------- | :---------------------------------------------------------------------------- |
| `error({ message = "..." })`                        | The message only. With `--debug`, also the stack traceback.                   |
| `error("...")`, a runtime error, or any other value | The name of the hook for most hooks, the error, and the Lua stack traceback.  |

Both fail the command in the same way: a failed `PreInstall` or `PostInstall` leaves no installed version behind.
`vfox env` and `vfox activate` print neither, and leave the SDK out; `vfox doctor` shows the message. Other fields of
the table are ignored, and a table whose `message` is blank or not a string is treated as any other error.

- The return value of `PostInstall` is ignored, so returning a value there does not stop the installation. Raise an error.
- Do not call `os.exit` in a hook. It raises an ordinary error, with a traceback.

vfox 1.1.1 and earlier print such a table as `table: 0x...`. A plugin that supports them can check `RUNTIME.version`:

```lua
-- at_least is the plugin's own version comparison.
local function refuse(message)
    if at_least(RUNTIME.version, "1.1.2") then
        error({ message = message })
    end
    error(message, 0)
end
```

## Required hook functions

### PreInstall

This hook function is called before the installation of the SDK. It is used to return the pre-installation information,
such as
the specific version, download source, and other information. `vfox` will help you download these files to a specific
directory
in advance. If the file is a `.tar.gz`, `.tgz`, `.tar.xz`, `.tar.bz2`, `.tar.zst`, `.tzst`, `.zip` or `.7z` file, `vfox`
decompresses it directly. The extension must be in lower case. Any other file, including a plain `.tar`, is moved into
the install directory as it is, and `PostInstall` can handle it.

A remote URL is downloaded, checked against the checksum and unpacked. A local file path is moved, not copied, into the install directory as it is, without being unpacked. Its checksums are checked just before it is moved. If the install fails later, in `PostInstall` too, local files that were already moved are moved back. If one cannot be moved back, for example because another file is at its old path, the files are kept in a `kept-` directory next to the versions, and the error says where. A checksum given with a directory is ignored. `file://` URLs are not supported.

By default, `vfox` reads the file name from the URL. If the last item in the URL is not a valid file name, you should
specify the file name by appending a fragment at the end, so that `vfox` can identify the file format and decompress it.
For example: `https://example.com/1234567890#/filename.zip`.

A plugin does not need a retry loop of its own: users can turn on retries for this download with `plugin.http.retries`, and the functions of the `http` module take `retries`. See [HTTP Library](../library/http.md).

`ctx.version` is the version to install as the user typed it after `@`, or as `.vfox.toml` names it, so `PreInstall` must resolve a partial version such as `1` or `lts/*` itself. The version it returns becomes the name of the installation: returning `ctx.version` for `sdk@1` installs a version called `1`. `vfox` changes two things in a version typed on the command line before it calls the hook: `vfox install` and `vfox exec` drop a leading `v`, unless a version of that exact name exists, and `vfox install` replaces `latest` with the first version [`Available`](#available) returns. `latest` still reaches the hook from `vfox exec <sdk>@latest`, from `vfox plugin run`, and from a `.vfox.toml` that says `latest` (`vfox install --all`, or `vfox install <sdk>` without a version), so a plugin that accepts it there has to resolve it.

A result without a `version` is an error and `vfox` asks the user nothing: `{}` ends with `plugin [PreInstall] method error: no version number provided` and `nil` with `no installable runtime provided`. `vfox` only offers to pick from the available versions when `vfox install <sdk>` is typed in a terminal without a version and the project's `.vfox.toml` does not name one, and it does so before `PreInstall` runs. See [Errors in hooks](#errors-in-hooks) for failing with a message of your own.

The version returned, and the `name` and `version` of each item in `addition`, become parts of folder names, so they must not be `.` or `..` or contain `/` or `\`. `vfox` refuses such a result before it writes anything, with an error such as `plugin [PreInstall] method error: invalid version "x/.."` (`invalid addition name` or `invalid addition version` for an addition). The version asked for may hold a slash (for example `lts/*`), as long as `PreInstall` resolves it to a version that does not.

To check a build path before downloading, pass the version you will **return** to `ctx.installPathFor(version)`, not a request such as `lts/*`. It returns the main runtime path that `PostInstall` will see in `ctx.sdkInfo[PLUGIN.name].path`, or `nil, message` for an invalid version. It creates nothing. Use the path as returned rather than reconstructing it: it accounts for `VFOX_HOME`, `storage.sdkPath` and plugin aliases. For `install --as`, the copy name fixes the path regardless of the argument. On older vfox versions the function is absent, so check `if ctx.installPathFor then` first.

`ctx.installedSdks` lists the installed versions, keyed by version string, in the same shape as in `PreUse` (a copy made with `vfox install --as` is left out). It also lists a version that another `vfox` is installing or reinstalling at that moment; if the version returned is one of those, `vfox` waits for that installation to finish and then calls `PreInstall` again. It also calls it again if another installation changed the list while `PreInstall` ran, so `PreInstall` can be called more than once for one install. Keep it free of steps that must not repeat, such as downloads or questions to the user: `vfox` downloads what it returns. A `PostInstall` cannot install a version that its plugin's `PreInstall` maps onto the version being installed: that install would wait for the installation that runs it, so it fails at once and says so. In a plain `vfox install`, if the version returned is already installed, `vfox` reports it as installed and downloads nothing. A plugin that renamed its versions can use this to return the name an existing installation has, so the same release is not installed twice under two names. For `vfox install --as` and `vfox install --reinstall` the table is empty, so the version is resolved as it was typed and the copy or the reinstalled version gets its payload from what `PreInstall` returns for it, as without this table. The name of a copy cannot be returned: `vfox` refuses it, also while `vfox install --as` is still making the copy.

`ctx.options` <Badge type="tip" text=">= 1.1.2" vertical="middle" /> holds the [attributes](../../guides/quick-start.md#tool-attributes) of the `.vfox.toml` entry that the version comes from: with `vfox install --all`, and with `vfox install alpha` when the project sets the version. For `alpha = { version = "1.0.0", flavor = "zts" }`, `ctx.options.flavor` is `"zts"`. `PostInstall` receives the same table.

- Every value is a string: `static = true` arrives as `"true"`, and `static = false` as `"false"`, which is true in a Lua condition. Compare it: `ctx.options.static == "true"`.
- `version` and `unlink` are not in the table.
- The table is empty for a tool without attributes and for a version that was typed, such as `vfox install alpha@1.0.0`. On older vfox versions it is absent, so read it with `local options = ctx.options or {}`.
- `vfox` records the options in the receipt of the version, and `vfox install --reinstall` passes the recorded ones again, whatever `.vfox.toml` says by then, also after a reinstall that failed. For a version without recorded options, which an older `vfox` installed, it passes those of the entry if the version comes from one.
- Options do not change the name a version is installed under.

::: warning
Options come from a file in a project that the user may have just cloned. Check a value before you use it in a path or a URL, and never put one into a shell command.
:::

```lua
function PLUGIN:PreInstall(ctx)
    --- the version to install, as typed: it can be partial, such as "1"
    local version = ctx.version
    --- the current version of vfox running
    local runtimeVersion = RUNTIME.version
    --- installed versions, keyed by version string, as in PreUse
    --- For example, if "OTP-29.1.2" is installed:
    --- local sdkInfo = ctx.installedSdks['OTP-29.1.2']
    local installedSdks = ctx.installedSdks
    --- attributes of the tool in .vfox.toml, as strings
    local options = ctx.options or {}
    return {
        --- sdk version
        version = "xxx",
        --- remote URL (http:// or https://) or local file path [optional]
        url = "xxx",
        --- request headers for remote URL [optional]
        headers = {
            ["xxx"] = "xxx",
        },
        --- note information [optional]; passed unchanged to PostInstall, for example to carry the resolved release
        note = "xxx",
        --- SHA256 checksum [optional]
        sha256 = "xxx",
        --- md5 checksum [optional]
        md5 = "xxx",
        --- sha1 checksum [optional]
        sha1 = "xxx",
        --- sha512 checksum [optional]
        sha512 = "xxx",
        --- additional files [optional]
        addition = {
            {
                --- additional file name !
                name = "xxx",
                --- other fields are the same as above
            }
        }
    }
end
```

A URL fragment that sets the file name must start with `/` and contain a `.`: `#filename.zip` is ignored. Without such a fragment, if the last item of the URL path has no `.`, `vfox` takes the name from the URL it was redirected to. A file whose name is not recognised as an archive is not unpacked, and the install is still reported as successful.

A checksum is the bare hexadecimal digest of the downloaded file. A trailing newline or space, a whole line from `sha256sum`, or a `sha256:` prefix makes the install fail with `checksum error`. Write the digest in lower case: `vfox` 1.1.1 and earlier do not accept upper case. Every one of `sha256`, `md5`, `sha1` and `sha512` that is not empty must match; `vfox` 1.1.1 and earlier check only the first, in that order, and do not check local files. If all are empty, the file is not checked unless [`security.requireChecksum`](../../guides/configuration.md#security-settings) is enabled, in which case `vfox` refuses the install before downloading anything; `vfox doctor` also notes versions installed without a checksum as `sdk.unverified`. `security.requireChecksum` only covers files returned from `PreInstall`, not downloads a plugin performs itself (with `http` in `PreInstall` or in `PostInstall`) or installers it runs.

### Available

This hook function is called when the `vfox search` command is executed. It is used to return the current available
version
list. Return an empty array if there are no versions, or raise an error if the version list could not be read.

`vfox install <sdk>@latest` and `vfox use <sdk>@latest` take the first entry of the list, whatever its version number is, so put the version that `latest` should mean first.

```lua
function PLUGIN:Available(ctx)
    --- input parameters, array
    local args = ctx.args
    return {
        {
            version = "xxxx",
            note = "LTS",
            addition = {
                {
                    name = "npm",
                    version = "8.8.8",
                }
            }
        }
    }
end
```

An entry can set `prerelease = true` (default: `false`). `vfox install <sdk>@latest` and `vfox use <sdk>@latest` take the first unmarked entry, or the first entry if all are marked. Marked versions still appear in `vfox search` and can be installed by name.

::: warning Cache

`vfox` caches non-empty results from the `Available` hook to reduce network requests. The default cache time is `12h`.
After an empty result, the next search runs the hook again. For details, see [Cache Settings](../../guides/configuration.md#cache-settings).

A search with plugin arguments, such as `vfox search <sdk-name> --no-cache`, is not cached, so the hook runs every time. If
your plugin refreshes its list on such a flag, also delete `.available.cache` in the plugin directory, so that the next
search without arguments is fresh too.

:::

### EnvKeys

It is used to return the environment variables that need to be configured when using the SDK.

```lua
function PLUGIN:EnvKeys(ctx)
    local mainSdkInfo = ctx.main
    local mainPath = mainSdkInfo.path
    local mainVersion = mainSdkInfo.version
    local mainName = mainSdkInfo.name
    local sdkInfo = ctx.sdkInfo['sdk-name']
    local path = sdkInfo.path
    local version = sdkInfo.version
    local name = sdkInfo.name
    return {
        {
            key = "JAVA_HOME",
            value = mainPath
        },
        --- NOTE: If you need to set multiple PATH paths, just pass multiple PATHs, vfox will automatically deduplicate and set them in the order of configuration
        {
            key = "PATH",
            value = mainPath .. "/bin"
        },
        {
            key = "PATH",
            value = mainPath .. "/bin2"
        }
    }
end
```

`ctx.main.path` is the directory to build `PATH` and variables such as `JAVA_HOME` from. `ctx.path` holds the same value, and so does the `path` of the entry in `ctx.sdkInfo` that has the plugin's name. When `vfox` sets up a shell for a version in use, it is the link of the scope: `<project>/.vfox/sdks/<sdk>`, `~/.vfox/sdks/<sdk>` or a link in the directory of the session, each pointing at the runtime directory of the version. `vfox` also calls the hook with the runtime directory itself, for example in `vfox exec` and `vfox doctor`, and when `vfox use` checks the version it switched to.

`ctx.sdkInfo` lists the main runtime under the plugin's name and each `addition` under the `name` that `PreInstall`
returned, in every hook that receives it. In `vfox` 1.1.1 and older, hooks that run after the installation, such as
`EnvKeys` and `PreUninstall`, list an addition only as `add-<name>`. Every hook now has that key as well, so a plugin
that goes through the whole table meets an addition twice.

`ctx.options` <Badge type="tip" text=">= 1.1.2" vertical="middle" /> holds [attributes](../../guides/quick-start.md#tool-attributes) from `.vfox.toml`, as strings and without `version` and `unlink`, as in [`PreInstall`](#preinstall). Which ones depends on the command:

- `vfox env`, `vfox activate`, and `vfox exec alpha` without a version: those of the entry that selects the version.
- `vfox use`, `vfox unuse` and `vfox uninstall`: those of the entry in the scope that they change, also for a version that was typed. With `vfox use -p alpha@2.0.0` the entry of the project keeps its attributes, so the plugin gets them for `2.0.0`.
- `vfox doctor` and `vfox info --json`: those of the entry that selects the version, if the version is in effect. For any other version they are the options in its receipt, which it was installed with.
- `vfox exec alpha@1.0.0` and `vfox link`: none, the table is empty.

An entry can change after the version was installed, so the options may not be the ones it was installed with. If they decide what is in the directory, check what is there.

## Optional hook functions

::: warning
You must delete the corresponding `.lua` file if you do not need these hook functions!
:::

### PostInstall

This hook function is called after the `PreInstall` function is executed. It is used to execute additional operations,
such
as compiling source code, etc. Implement as needed.

To run a program such as `./configure` or `make`, use the [Process Library](../library/process.md): it takes a list of arguments, so paths need no quoting for a shell.

```lua
function PLUGIN:PostInstall(ctx)
    --- directory of this installation: <install root>/<sdk>/v-<version>
    local rootPath = ctx.rootPath
    local runtimeVersion = RUNTIME.version
    --- Main SDK entry
    local sdkInfo = ctx.sdkInfo['sdk-name']
    local path = sdkInfo.path
    --- Installed name: resolved release, or copy name from --as
    local version = sdkInfo.version
    local name = sdkInfo.name
    --- Resolved release, when PreInstall returns it as note
    local resolvedVersion = sdkInfo.note
    --- Attributes of the tool in .vfox.toml, as in PreInstall
    local options = ctx.options or {}
end
```

The unpacked runtime is inside `ctx.rootPath`, at `ctx.sdkInfo['sdk-name'].path`. `ctx.rootPath` is neither the install root (`$VFOX_HOME/cache`, or `storage.sdkPath` when it is set) nor the directory of the SDK in it.

What `PostInstall` returns is ignored. To report a failure, raise an error (see [Errors in hooks](#errors-in-hooks)).

For a copy made with `vfox install --as`, `sdkInfo.version` is the name of the copy (for example `3.12-db`), the same name as its directory. `PreInstall` is still called with the version the user asked for, and the version it returns is the one the copy resolved to. `PostInstall` is not given that resolved release separately. If it needs the release, return it as `note` from `PreInstall` and read `sdkInfo.note`; `note` is passed through unchanged. For a normal install, `sdkInfo.version` is already the resolved release. The `note` value reaches `PostInstall` and only the first `Fingerprint` call after the install; when `vfox doctor` runs `Fingerprint` again later, `sdkInfo.note` is an empty string.

### PostMigrate

<Badge type="tip" text=">= 1.1.2" />

An optional hook in `hooks/post_migrate.lua` (or `main.lua`) for SDKs that embed their installation paths in files, such as launchers or configuration. [`vfox migrate`](../../usage/core-commands.md#migrate) calls it once per complete, moved installation, including named copies but not versions registered with `vfox link`, after saving `storage.sdkPath` and releasing the migration locks.

```lua
function PLUGIN:PostMigrate(ctx)
    local oldRoot = ctx.oldRootPath -- version directory before the move
    local newRoot = ctx.rootPath    -- version directory after the move
    local main = ctx.sdkInfo[PLUGIN.name] -- the main runtime at its new path
    -- Repair files in the moved runtime that still name oldRoot.
end
```

The layout of `ctx.sdkInfo` is the same as for `PostInstall`, with the current paths (no install-time notes). The hook may run other vfox commands. Keep it idempotent, and raise an error if a repair cannot be completed. The return value is ignored. A failure warns with a reinstall command; it does not undo the move or prevent repairs of other versions. When possible, vfox records fingerprint facts before moving the SDK, while old paths still work. After a successful hook, vfox refreshes changed fingerprint facts of an existing receipt when the plugin provides `Fingerprint`; pre-existing drift, unreadable facts, and other receipt fields are preserved. If the receipt cannot be refreshed, vfox warns separately without recommending a reinstall; a successful repair remains a success. An interrupted reinstall can be recovered before the move so the original paths can be fingerprinted. If a trustworthy pre-repair fingerprint is unavailable, changed facts are not adopted. No `PostMigrate` hook runs for a migration rolled back before committing the configuration.

This hook does not run for a manual move, a copied home, or on older vfox releases, and it does not run automatically at shell activation. If a process is interrupted after the move was committed but before its hook completed, reinstall the affected version. Plugins without this hook retain their existing behavior.

### PreUse

When the user uses `vfox use`, the plugin's `PreUse` function is called. It can replace the version the user entered with
another installed one. `ctx.installedSdks` lists the installations of versions only: a copy made with `vfox install --as` is left out, since it is selected only by its own name. It is a table keyed by version and has no order, so sort its keys if the order matters.

- If `PreUse` returns a table with a non-empty `version`, `vfox` uses exactly that version, which must be installed. It does not match prefixes afterwards, so with `return { version = ctx.version }`, `vfox use sdk@21` fails with `sdk@21 is not installed`.
- If it returns `nil`, or a table whose `version` is missing or empty (`{}`, for example), `vfox` resolves what the user typed: the installed version of that exact name, otherwise the newest installed version whose name starts with the typed text and a dot. `21` finds `21.0.12+8-tem`, but `21.0.12` does not.
- Any other result, such as `return "1.2.3"`, is an error.

```lua
function PLUGIN:PreUse(ctx)
    local runtimeVersion = RUNTIME.version
    --- user input version
    local version = ctx.version
    --- user current used version
    local previousVersion = ctx.previousVersion

    --- installed sdks (keyed by version string)
    --- For example, if you have version "1.19.2" installed, use:
    --- local sdkInfo = ctx.installedSdks['1.19.2']
    --- Only the exact name of an installed version has an entry: for "1" this can be nil
    local sdkInfo = ctx.installedSdks[version]
    if sdkInfo == nil then
        --- let vfox resolve what the user typed
        return nil
    end
    local path = sdkInfo.path
    local name = sdkInfo.name
    local sdkVersion = sdkInfo.version

    --- working directory
    local cwd = ctx.cwd

    --- user input scope
    --- could be one of global/project/session
    local scope = ctx.scope

    --- return the version information
    return {
        version = sdkVersion,
    }
end
```

`ctx.options` <Badge type="tip" text=">= 1.1.2" vertical="middle" /> holds the [attributes](../../guides/quick-start.md#tool-attributes) that the entry of `ctx.scope` already has, which `vfox use` keeps when it writes the version. The table is empty when the entry has none, and when the plugin is only asked which installed version a typed one stands for, as by `vfox exec`.

### ParseLegacyFile

This hook is used to parse other configuration files to determine the version of the tool. For example, the
`.nvmrc` file of `nvm`, the `.sdkmanrc` file of `SDKMAN`, etc.

::: danger
This hook must be used with the `legacyFilenames` configuration item to tell `vfox` which files your plugin can parse.
:::

::: tip Strategy Configuration
When implementing this hook function, you can access the user-configured parsing strategy through `ctx.strategy`. For detailed strategy configuration, please refer to the [Configuration Documentation](../../guides/configuration.md#legacy-version-file).
:::

::: tip Copies
`getInstalledVersions()` lists the installations of versions only: a copy made with `vfox install --as` is left out, since it is selected only by its own name.
:::

`ctx.getInstalledVersions()` returns the versions newest first, in the order of `vfox list`: numbers compare as numbers (`10.0.0` comes before `9.0.0`), a leading `v` is ignored (`v3.0.0` sorts as `3.0.0`), a pre-release comes after its release (`2.0.0` before `2.0.0-rc1`), and names that do not start with a number, such as `dev`, come last.

**location**: `metadata.lua`

```lua
--- The list of legacy file names that the current plugin supports parsing, such as: .nvmrc, .node-version, .sdkmanrc
PLUGIN.legacyFilenames = {
    '.nvmrc',
    '.node-version',
}
```

**location**: `hooks/parse_legacy_file.lua`

```lua
function PLUGIN:ParseLegacyFile(ctx)
    local filename = ctx.filename
    local filepath = ctx.filepath
    --- Parsing strategy (latest_installed, latest_available, specified)
    local strategy = ctx.strategy
    --- Get the list of versions of the current plugin installed
    --- It takes no arguments: call it with a dot, not a colon
    local versions = ctx.getInstalledVersions()

    return {
        --- need to return the specific version
        version = "x.y.z"
    }
end
```

### PreUninstall

This is called before the SDK is uninstalled. If the plugin needs to perform some operations before
uninstalling, it can implement this hook function. For example, cleaning up the cache, deleting configuration files, etc.

**Location**: `hooks/pre_uninstall.lua`

```lua
function PLUGIN:PreUninstall(ctx)
    local mainSdkInfo = ctx.main
    local mainPath = mainSdkInfo.path
    local mversion = mainSdkInfo.version
    local mname = mainSdkInfo.name
    --- Other SDK information, the `addition` field returned in PreInstall, obtained by name
    local sdkInfo = ctx.sdkInfo['sdk-name']
    local path = sdkInfo.path
    local version = sdkInfo.version
    local name = sdkInfo.name
end
```

#### Skip the installer cleanup {#skip-the-installer-cleanup}

<Badge type="tip" text=">= 1.1.2" vertical="middle" /> On Windows, a plugin that runs the official installer of an SDK may have to run its uninstaller or remove registry entries here. When that fails, the version stays installed. To let users remove it all the same with [`vfox uninstall --skip-installer-cleanup`](../../usage/core-commands.md#uninstall), declare the support:

**Location**: `metadata.lua`

```lua
PLUGIN.canSkipInstallerCleanup = true
```

The hook still runs then, with `ctx.skipInstallerCleanup` set to `true`. Leave out only the external scripts and uninstallers, and keep all other checks:

```lua
function PLUGIN:PreUninstall(ctx)
    check_installation(ctx.main.path)
    if not ctx.skipInstallerCleanup then
        run_official_uninstaller(ctx.main.path)
    end
end
```

`ctx.skipInstallerCleanup` is `false` in every other uninstall. Without the declaration, `vfox` refuses the option for the plugin. `vfox` 1.1.1 and earlier ignore the field and do not pass the value: a missing `ctx.skipInstallerCleanup` (`nil`) means `false`, as in the check above.

### Fingerprint

Some SDKs change themselves after they are installed: `flutter upgrade` moves its git checkout to another commit,
`npm install -g npm` replaces npm. `vfox` manages versions by directory, so by itself it cannot tell that
`flutter@3.47.4` is no longer 3.47.4.

This hook returns the facts that identify an installation. `vfox` calls it right after an installation (and after
`vfox link`) and keeps the result in the version's receipt. `vfox use` and `vfox doctor` call it again and warn when the
facts are no longer the same, with the same message and the same way out (`vfox install --reinstall`) for every plugin.

Return only what identifies the SDK itself. Changes the user is meant to make, such as global packages, must not be part of it.
Return `nil` when there is nothing to check.

::: warning
The hook runs on every `vfox use`. It must only read, must not use the network, and must be fast (well under 50 ms).
Reading a few files is the way to go; starting processes is not.
:::

**Location**: `hooks/fingerprint.lua`

```lua
function PLUGIN:Fingerprint(ctx)
    --- main runtime directory
    local path = ctx.path
    local version = ctx.version
    --- Main SDK entry, same table as in PostInstall; note is set only on the first call
    local sdkInfo = ctx.sdkInfo['sdk-name']

    --- A flat table of facts. Values are compared as text.
    return {
        facts = {
            head = read_git_head(path),
        },
    }
end
```

::: tip Linked SDKs
Facts are also recorded for an SDK registered with `vfox link`, but a change in them is only a notice there:
`vfox` does not own that SDK.
:::

### Detect

This hook finds SDKs that are already on the machine and that `vfox` did not install, such as the JDKs of the system
package manager, of an IDE or of a CI runner. `vfox link --detect <sdk>` calls it. If you return a link such as
`current`, vfox links the directory it points to at detection time, so the version stays on that release. <Badge type="tip" text=">= 1.1.2" vertical="middle" />

Return the SDK directory (the one `EnvKeys` receives as `ctx.main.path`, directly or through a link `vfox` makes) and the name to link it under. The name is used as
written, so make it something a user would type, like `21.0.3-tem`. It must start with a letter or digit and may then contain letters, digits, `.`, `_`, `+` and
`-`. `latest` and `system` are reserved.

`vfox` skips an entry with any other name or without a `path`, and says so. It drops an entry that repeats a name returned before it without a message. It also skips an entry, and says so, when a version of that name already exists, when the name is an alias of the SDK, when a linked version already points at the same path, when the path is inside a directory of `vfox` itself (installed versions, `sdks` links, plugins), or when the directory does not look like one of the plugin's SDKs. Links in the path are not resolved when it is compared with linked versions.

`ctx` is an empty table. Use `RUNTIME` for the platform.

[`vfox.managers`](../library/managers.md) lists what mise, asdf, Scoop, Homebrew and nvm installed, so the hook does not have to know their directories. <Badge type="tip" text=">= 1.1.2" vertical="middle" />

**Location**: `hooks/detect.lua`

```lua
function PLUGIN:Detect(ctx)
    local found = {}
    for _, home in ipairs(candidate_homes()) do
        local release = read_release_file(home)
        if release then
            table.insert(found, {
                version = release.version .. "-" .. release.vendor,
                path = home,
                note = "found in " .. home, -- optional
            })
        end
    end
    return found
end
```

### Paths

Build tools need the headers and libraries of an SDK, and only the plugin knows where they are inside an installed version. This hook says where they are: `vfox include-path <sdk>[@<version>]` prints the `include` directory and `vfox lib-path <sdk>[@<version>]` prints the `lib` directory, so a Makefile, or a script that generates a ninja file, can use them. In a Makefile:

```makefile
PYTHON_INCLUDE := $(shell vfox include-path python)
PYTHON_LIB := $(shell vfox lib-path python)
ifndef PYTHON_INCLUDE
$(error vfox include-path python failed)
endif
ifndef PYTHON_LIB
$(error vfox lib-path python failed)
endif
CFLAGS += -I"$(PYTHON_INCLUDE)"
LDFLAGS += -L"$(PYTHON_LIB)"
```

Return a table of directories keyed by name. `vfox` reads `include` and `lib` today; other names are accepted, but no command prints them yet. Each value must be an absolute path to an existing directory. `vfox` checks only the directory that was asked for. It cleans that path, unless the cleaned path would name another directory, as it can when `..` follows a link. Return `nil` when there is nothing to report.

Unlike the other hook files, `hooks/paths.lua` does not run while the plugin loads: `vfox` runs it, once, when it first needs this hook. A module of that name that the plugin `require`s for itself therefore works as it did before this hook existed, and a mistake in the file only shows up in the commands that use the hook. For the same reason, another hook can call a `PLUGIN:Paths` that is defined in `hooks/paths.lua` only after `require("paths")`. A `PLUGIN.Paths` that is not a function is not taken for this hook.

::: tip
Only `vfox include-path` and `vfox lib-path` call this hook; `vfox use`, `vfox env` and the other commands never do. It must still only read files and must not use the network.
:::

**Location**: `hooks/paths.lua`

```lua
function PLUGIN:Paths(ctx)
    --- main runtime directory of the installed version
    local path = ctx.path

    return {
        paths = {
            include = path .. "/include",
            lib = path .. "/lib",
        },
    }
end
```

### shadowHints

This is metadata, not a hook. After `vfox use`, `vfox` tells the user when a command of the SDK is not the one that runs
because another executable sits earlier in `PATH`. A plugin knows the usual culprits, so it can say what to do about them.
Each entry matches part of the path of the shadowing executable (case-insensitive) and adds a message and, optionally, a link.

Every entry whose `match` is part of the path is shown, in the order of the list, so give each message the narrowest `match` that fits. The path is compared as the operating system writes it: `/` is not changed into `\`, so list both spellings if a plugin needs both. An entry with an empty `match` is skipped.

**Location**: `metadata.lua`

```lua
PLUGIN.shadowHints = {
    {
        match = "pnpm",
        message = "pnpm installed its own node. Run `pnpm remove -g node`.",
        url = "https://github.com/version-fox/vfox-nodejs/blob/main/docs/pnpm.md",
    },
}
```

Detecting the shadowing itself is done by `vfox` for every plugin; there is no need to scan `PATH` in `PreUse`.

### depends

This is metadata, not a hook. It names the plugins whose SDKs this one needs at run time, as Elixir needs Erlang/OTP and Maven needs a JDK.

**Location**: `metadata.lua`

```lua
PLUGIN.depends = { "erlang" }
```

`vfox` installs nothing because of it and picks no version. It uses the version of each dependency that is in effect:

- [`vfox exec`](../../usage/core-commands.md#exec) adds the dependencies, and what those depend on, behind the SDKs named on the command line.
- [`vfox doctor`](../../usage/core-commands.md#doctor) reports `sdk.dependency-unselected` when nothing selects a dependency.
- `vfox install` prints a line before the installation when a dependency has no version in effect.

List plugin names without versions. An SDK that was added under another name with `vfox add --alias` is not matched. Entries that are not plugin names, and the plugin's own name, are ignored. An older `vfox` ignores the field.

## Wait in a hook

`os.sleep(seconds)` waits, for example before a hook asks a busy server again. It works the same on every platform, so a plugin does not have to run `sleep` or `ping` through `os.execute`.

```lua
os.sleep(5)
os.sleep(0.5)
```

`seconds` may have a fraction. A missing or negative value, NaN, infinity, a number of seconds beyond about 292 years, or a value that is not a number raises a Lua error. Under `vfox plugin test` and `vfox plugin run`, the wait also ends with a Lua error when `--timeout` expires.

`os.sleep` is not in vfox 1.1.1 and earlier. A plugin that needs it sets `minRuntimeVersion` in `metadata.lua` to the first vfox release that has it, so that an older vfox refuses the plugin. A plugin that also has to work on an older vfox can check `if os.sleep then` and keep its own way to wait.

## Errors in hooks

To stop an installation from `PreInstall` or `PostInstall`, raise an error with a string:

```lua
error("1.2.3 is not available for " .. RUNTIME.osType)
```

`vfox` prints `plugin [PreInstall] method error: <file>:<line>: <message>` and a Lua stack traceback, exits with status 1 and leaves no installed version behind. A table raised as an error is only printed as `table: 0x...`.

`os.exit` in a hook is a Lua error too, with the message `os.exit(3) called`, and does not end `vfox` with that status.

## Test Plugin

Run Lua assertions against your local plugin without installing it:

```shell
vfox plugin test .
vfox plugin run . PreInstall --input '{"version":"latest"}' --json
```

See [Test and debug a plugin](./testing.md) for HTTP fixtures, environment overrides, all hook inputs, and CI execution boundaries. Run real installations in disposable CI runners or VMs.

## Example

Here is an example of a plugin that supports the `Node.js`.

<https://github.com/version-fox/vfox-nodejs>

You can refer to this plugin to develop your own plugin.

## Publish to the public registry

`vfox` allows custom installation of plugins, such as:

```shell
vfox add --source https://github.com/version-fox/vfox-nodejs/releases/download/v0.0.5/vfox-nodejs_0.0.5.zip
```

In order to make it easier for your users, you can add the plugin to the public registry to list your plugin and easily install it with shorter commands, such as `vfox add nodejs`.

For details, see [How to submit a plugin to the public registry](./howto_registry.md).
