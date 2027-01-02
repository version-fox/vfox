# Core

## Search

View for all available versions of the specified SDK.

**Usage**

```shell
vfox search [options] <sdk-name> [...optionArgs]
```

`sdk-name`: SDK name, such as `nodejs`, `custom-node`.
`optionArgs`: Arguments for the plugin's `Available` hook, such as `--no-cache`. Whether they do anything depends on the plugin.

**Options**

- `--json` <Badge type="tip" text=">= 1.1.2" vertical="middle" />: Output the available versions as JSON, without opening the interactive picker.

Before a `--`, vfox reads `-h`, `-help`, `-debug` and `-json` as its own options wherever they are. Each one also works with two dashes and with a value, such as `--debug=false` or `--json=false`. The first other argument is the SDK name. Apart from `-h`, `-help`, `-debug` and `-json`, every argument after the SDK name goes to the plugin, `-v` and `--version` included. After a `--`, every argument goes to the plugin, except the SDK name when it comes after the `--`. The SDK name cannot start with a dash.

```shell
vfox search clang --no-cache
vfox search clang -- --help   # --help goes to the plugin
vfox search -- clang --help   # clang is the SDK name, --help goes to the plugin
```

With `--json`, the available versions are printed in the order returned by the plugin, with `null` where there is no note:

```json
{
  "sdks": [
    {
      "sdk": "nodejs",
      "versions": [
        {
          "version": "22.11.0",
          "note": "LTS",
          "additions": [{"name": "npm", "version": "10.9.0"}],
          "installed": false
        },
        {
          "version": "20.18.0",
          "note": null,
          "additions": [],
          "installed": true
        }
      ]
    }
  ]
}
```

When the plugin returns no versions, `"versions"` is `[]` and the exit status is `0`. `--json` never prompts to add a missing plugin; a missing plugin or failed lookup exits with `1` and writes nothing to stdout.

::: warning Cache

`vfox` will cache the non-empty results of the `search` command to reduce the number of network requests. The default cache time is `12h`. An empty result is not cached, so the next search runs the plugin again. A search with plugin arguments is not cached either, so the plugin runs every time. A plugin that refreshes its list on a flag such as `--no-cache` should also delete `.available.cache` in its directory, so that the next search without arguments is fresh too.

You can disable it through the following command.

```shell
vfox config cache.availableHookDuration 0
```

For details, see [Cache Settings](../guides/configuration.md#cache-settings).
:::

::: tip Quick install
Select the target version, and press Enter to install quickly.
:::

::: tip
If the plugin is not installed locally, `search` asks to fetch it from the remote repository and add it. In a non-interactive shell it does not ask: it stops and tells you to run `vfox add <plugin-name>` first.
:::

## Latest <Badge type="tip" text=">= 1.1.2" vertical="middle" /> {#latest}

Show the version that `install` would pick, without installing it.

**Usage**

```shell
vfox latest <sdk-name>[@<request>]
```

`sdk-name`: SDK name. The plugin has to be added already: `latest` does not add it.
`request`: What you would give `install`, such as `22`. Without it, or with `latest`, the command prints the newest version that is not marked as a pre-release.

```shell
$ vfox latest nodejs
24.1.0
$ vfox latest nodejs@22
22.16.0
```

Only the version goes to standard output, so a script can use it as it is:

```shell
version=$(vfox latest nodejs@22) && vfox install -y "nodejs@$version"
```

Everything else, such as what a plugin prints, goes to standard error. When there is no version, or the plugin fails, the command exits with status 1 and prints nothing to standard output.

::: tip
Without a request, the list comes from the [same cache as `search`](#search). With one, vfox asks the plugin each time. A plugin that does not resolve partial versions returns the request itself, so `vfox latest <sdk-name>@22` prints `22`, which is what `vfox install <sdk-name>@22` would try. [Aliases](#alias) are not resolved, as in `install`.
:::

## Install

Install the specified SDK version to your computer and cache it for future use.

**Usage**

```shell
vfox install <sdk-name>@<version>

vfox i <sdk-name>@<version>
```

`sdk-name`: SDK name

`version`: The version to install

**Options**

- `-a, --all`: Install all SDK versions recorded in .vfox.toml. A plugin named there that is not added yet is listed with the download URL from its registry manifest, and adding it runs the plugin's code, so it is added only after you confirm; the question defaults to no. If you answer no, `install --all` leaves out these plugins and their SDKs, names them, and still installs the SDKs of plugins that are already added. With `--yes`, `install --all` does not add such a plugin: it exits with status 1, names the plugin, and tells you to run `vfox add <name>` first, while the SDKs of plugins that are already added still install. Without `--yes` and without a terminal, `install --all` refuses and asks for `--yes`, whether or not a plugin would be added. The [attributes](../guides/quick-start.md#tool-attributes) of a tool are passed to its plugin, as they are by `vfox install <sdk-name>` when the project sets the version. <Badge type="tip" text=">= 1.1.2" vertical="middle" />
- `-y, --yes`: Quick installation, skip interactive prompts. `install --all` does not add plugins that only a `.vfox.toml` names; run `vfox add <name>` for each of them first.
- `-u, --use` <Badge type="tip" text=">= 1.1.0" vertical="middle" />: Use the installed version in the current shell session, as `vfox use` would, so it needs an activated shell (`vfox activate`) the same way. Cannot be combined with `--all`, takes a version (no picker) and one version per SDK.
- `--reinstall` <Badge type="tip" text=">= 1.1.0" vertical="middle" />: Replace an installed version with a fresh copy, for example after the SDK modified itself in place (see [Doctor](#doctor)). Give the version exactly as it is installed. A version registered with [`vfox link`](#link) cannot be reinstalled. A copy made with `--as` is reinstalled from the version it was asked for, under its own name, and only if that still resolves to the version it was installed as. The plugin gets the [attributes](../guides/quick-start.md#tool-attributes) that the version was installed with. If the reinstall fails, the installed version stays as it was; if it is interrupted, for example with Ctrl-C, the next `vfox install` or `vfox uninstall` of the version puts it back first. Until the reinstall is finished, both copies take up disk space. <Badge type="tip" text=">= 1.1.2" vertical="middle" />
- `--as <name>` <Badge type="tip" text=">= 1.1.1" vertical="middle" />: Install the version as a second copy under this name, so that the same version can be installed more than once. The name cannot be only digits and dots, such as `3.12` or `3.12.7`, since that reads as a version number, and it cannot be an [alias](#alias) of the SDK. Cannot be combined with `--all`, `--reinstall` or `--locked`, and takes one version. The note on named copies below explains it.
- `--locked` <Badge type="tip" text=">= 1.1.2" vertical="middle" />: Install only what `vfox.lock` in the current directory records for this platform, verifying every download against its locked checksums before anything is unpacked and before `PostInstall` runs. Reads `.vfox.toml` (or `vfox.toml`) and `vfox.lock` in the current directory only, and never writes `vfox.lock`. Refuses missing or unreadable lock files, missing tool/platform entries, version mismatches, `--as`, typed versions other than the locked version, and tools that are only in global or session scope before downloading anything. `system` and linked versions are skipped with a notice. An already-installed version is checked against its receipt as `vfox lock --check` does; on a difference or a missing receipt, it exits with status 1 and suggests `vfox install --reinstall --locked`. URLs are not compared, so mirrors continue to work. A locked source without a checksum prints a notice and still obeys `security.requireChecksum`.

::: tip Named copies <Badge type="tip" text=">= 1.1.1" vertical="middle" />
`--as` gives a second installation of a version you already have, for example one Python 3.12 for CUDA work and another for database work:

```shell
vfox install python@3.12
vfox install python@3.12 --as 3.12-db
vfox use python@3.12-db
```

`python@3.12` still means the plain installation, and `vfox list python` shows the copy next to the version it copies, as `3.12-db (3.12.7)`. <Badge type="tip" text=">= 1.1.1" vertical="middle" /> A copy is used, listed, aliased and uninstalled by its own name, and uninstalling it leaves the version it was copied from alone. The name follows the rules of [`vfox link`](#link), with one addition: it cannot be only digits and dots. It must not be installed or linked already, and it cannot be an alias of the SDK. When the version in use is uninstalled, `vfox` switches to another installation of a version, and to a copy only when no other installation is left.

A name exists only on the machine that made it, so a `.vfox.toml` that uses it needs the same `vfox install ... --as` on each machine.
:::

::: tip
You can install multiple SDKs at the same time by separating them with space.

```shell
vfox install nodejs@20 golang ...
```

:::

::: tip
Quick installation, skip interactive prompts​​

```shell
vfox install --yes nodejs@20
vfox install --yes --all
```

With `--all`, `--yes` still refuses to add plugins that are not added yet; run `vfox add <name>` for them first.

:::

## Use

Set the runtime version.

**Usage**

```shell
vfox use [options] <sdk-name>[@<version>]...

vfox u [options] <sdk-name>[@<version>]...
```

`sdk-name`: SDK name

`version`[optional]: Use the specified version of the runtime. If not passed, you can select it from the list.

Several SDKs <Badge type="tip" text=">= 1.1.2" vertical="middle" />: `use` takes a list and selects each SDK in the same scope, in order. If one fails, the others are still selected, and the command names the failures and exits with status 1. A list never asks for a version: without one, an SDK takes the version in the project's `.vfox.toml`, `vfox.toml` or `.tool-versions`, and fails if there is none. Legacy version files such as `.nvmrc` are not read here. Two versions of one SDK are refused before anything changes. So is a name without a version that follows another one and is not an added plugin, such as `lts` in `vfox use nodejs lts`: it is probably a version, to be written as `nodejs@lts`.

**Options**

- `-g, --global`: Effective globally
- `-p, --project`: Effective in the current directory(`$PWD`)
- `-s, --session`: Effective within the current Shell session

::: tip Default scope

`Session` scope.

It needs an activated shell (`vfox activate`). Without one, `use` refuses on Unix-like systems, whatever the scope, and switches to the `Global` scope with a warning on `Windows`.
:::

The version `system` takes the SDK out of vfox in that scope, as in asdf and mise: `vfox env` puts nothing of the SDK on `PATH` and does not fall back to a lower scope, so the shell finds whatever is on `PATH` outside vfox. Nothing is installed under that name, so `vfox use` writes it to the scope without checking for an installed version, makes no link, and removes the links of the version the scope selected before. `<sdk> = "system"` in a `.vfox.toml` and `<sdk> system` in a `.tool-versions` work the same way. [`vfox unuse`](#unuse) removes it, and the scope below applies again. When the configured version is `system`, `vfox exec` also runs its command with nothing of the SDK on `PATH`. `vfox install <sdk>@system` and `vfox exec <sdk>@system` fail; select it with `vfox use <sdk>@system` instead. <Badge type="tip" text=">= 1.1.2" vertical="middle" />

```shell
vfox use -g nodejs@20.0.0
vfox use -p nodejs@20.0.0 golang@1.23.0   # both for the current directory
vfox use -s nodejs@system   # this shell uses the nodejs on PATH outside vfox
```

### The name a version was installed as <Badge type="tip" text=">= 1.1.2" vertical="middle" /> {#installed-as}

A plugin can turn a name such as `stable` or `lts` into a release: `vfox install flutter@stable` keeps the release under its version number. `use`, `uninstall`, `info`, `include-path` and `lib-path` accept that name too:

```shell
vfox install flutter@stable     # installs 3.24.0, for example
vfox use -p flutter@stable      # writes 3.24.0 into .vfox.toml
vfox uninstall flutter@stable   # removes 3.24.0
```

- The name is looked up last. An installed version or an [alias](#alias) of that name comes first. For `use`, so do the version the plugin selects for it and the newest version that starts with it (`20.19.0` for `20`), and the other commands follow `use` when a version was installed as the name.
- When several versions were installed as the name, the newest one is used. `uninstall` removes nothing then and lists them, also when `use` would select another version for the name, or when vfox cannot tell what a version was installed as, for example because its installation was interrupted.
- The name is the one given to the install that created the version. Installing `stable` again while its release is already installed adds nothing, `install --reinstall` replaces the name with the version you give it, and neither versions installed before vfox kept receipts nor copies made with `install --as` are found this way. `latest` and `system` never are.
- Only what you type is looked up. A version file has to name the version.

[`vfox exec`](#exec) follows the channel instead: it asks the plugin which release `stable` is now, and installs that release if it is missing. So once a channel has moved, `use` and `exec` can pick different releases. Only when the plugin cannot say, for example without a network, does `exec` run the installed version.

## Unuse

Unset the runtime version from a specific scope.

**Usage**

```shell
vfox unuse [options] <sdk-name>
```

`sdk-name`: SDK name

**Options**

- `-g, --global`: Remove from global scope
- `-p, --project`: Remove from project scope (current directory)
- `-s, --session`: Remove from session scope (current Shell session)

::: tip Default scope

`Session` scope.

It needs an activated shell (`vfox activate`), as `vfox use` does. Without one, `unuse` refuses on Unix-like systems and switches to the `Global` scope with a warning on `Windows`. `-g` and `-p` work without it.
:::

::: warning Effect
After using `unuse`, the SDK will no longer be active in the specified scope. If the SDK is configured in other scopes, those will take precedence according to vfox's scope hierarchy (Project > Session > Global).
:::

## Uninstall

Uninstall the specified version of the SDK.

**Usage**

```shell
vfox uninstall <sdk-name>@<version>
vfox un <sdk-name>@<version>
vfox uninstall --skip-installer-cleanup <sdk-name>@<version>
```

`sdk-name`: SDK name

`version`: The specific version number. It is required: `vfox uninstall <sdk-name>@` with nothing after the `@` is refused. A [name the version was installed as](#installed-as), such as `stable`, works when it stands for one installed version only.

If the version is the global version, the newest other installed version becomes the global version. Copies made with `install --as` are used only when nothing else is left. <Badge type="tip" text=">= 1.1.1" vertical="middle" /> A version the plugin cannot set up is skipped with a warning, and if no version can take over, nothing is removed. When it was the only installed version, the global version is unset. A version that is linked into the directory of the one being uninstalled cannot take over either: it stops working, and a warning names it. If it is the global version, nothing is removed until the global version is switched or unset. The entry of a version that stops working is kept, and [`vfox doctor`](#doctor) reports it. If some files of the version, or global links to it, cannot be deleted, the version is uninstalled all the same, the command fails and says what is left, and the next uninstall of that version deletes the rest, whether it was installed again or not.

If `install --reinstall` failed and the version is gone, `vfox uninstall` removes the receipt `vfox` kept to repeat it. <Badge type="tip" text=">= 1.1.2" vertical="middle" />

If the global config (`.vfox.toml` in the user root, which is `~/.version-fox` if that directory contains any of `plugin`, `temp`, `tmp`, `sdks`, `config.yaml`, `projects`, `.vfox.toml`, `vfox.toml`, or `.tool-versions`, otherwise `~/.vfox`) cannot be read, for example because of a syntax error, no version of any SDK is uninstalled, as the file may name that version or one linked into it. Correct the file, or delete it, and try again.

**Options**

- `--skip-installer-cleanup`: Windows only. Some SDKs are installed by running their official installer, and their plugin cleans up after it before the version is removed. If that cleanup fails, for example because a policy blocks PowerShell scripts or the uninstaller is broken, nothing is removed. This option removes the version without that cleanup. <Badge type="tip" text=">= 1.1.2" vertical="middle" />

`--skip-installer-cleanup` takes one version, by its exact name in `vfox list`, which can be that of a copy made with `install --as`. An alias, a prefix, a linked version, and an SDK whose plugin does not [support the option](../plugins/create/howto.md#skip-the-installer-cleanup) are refused, and nothing changes then. `vfox` never uses it by itself, and no configuration or environment variable turns it on. A warning names the version and its directory: registry entries, shortcuts and file associations of the installer may be left behind.

::: tip Linked versions <Badge type="tip" text=">= 1.1.0" vertical="middle" />
Uninstalling a version registered with [`vfox link`](#link) removes the link only. The SDK it points to is left untouched.
:::

## Prune <Badge type="tip" text=">= 1.1.2" vertical="middle" /> {#prune}

Remove the installed versions that nothing `vfox` knows of selects.

**Usage**

```shell
vfox prune [<sdk-name>...] [--dry-run] [-y]
```

`sdk-name`: SDK name, if not passed, every SDK is checked.

**Options**

- `--dry-run`: Show which versions would be removed and why, and remove nothing, also together with `-y`.
- `-y, --yes`: Remove the versions without asking.

Run it with `--dry-run` first:

```shell
$ vfox prune --dry-run
nodejs  18.20.4  182 MB  installed 2026-03-02  not selected by global, 2 shells, the current directory, 3 known projects
nodejs  20.11.0  190 MB  installed 2026-05-14  not selected by global, 2 shells, the current directory, 3 known projects
Would remove 2 versions (372 MB). Nothing was removed.
```

Without `--dry-run`, `vfox prune` shows the same list, asks once and then removes each version the way [`vfox uninstall`](#uninstall) does. In a non-interactive shell it needs `-y`: without it, nothing is removed and the exit status is `1` if there is something to remove. A version that cannot be removed does not stop the others: the command names it and exits with `1`. A version that something selects by the time it is its turn, or that another shell has removed, is left alone.

These versions are kept:

- the versions set in the global scope, in the session of an open shell, in the current directory and in the projects `vfox` knows. Legacy version files such as `.nvmrc` count where `vfox env` reads them. A partial version such as `20` keeps the one version that `vfox use` picks for it.
- a version that an [alias](#alias) names.
- [linked](#link) versions, and a version that another one is linked into.
- copies made with `vfox install --as`.
- versions without a receipt, which an older `vfox` installed (`vfox doctor --adopt` writes one).
- versions that are still being installed.

If one of the version files cannot be read, `vfox prune` stops and removes nothing.

::: warning Not selected does not mean unused
`vfox` knows a project once `vfox use -p` or `vfox install --all` ran in it. It keeps the paths in the file `projects` in the user root (`~/.version-fox` if that directory contains any of `plugin`, `temp`, `tmp`, `sdks`, `config.yaml`, `projects`, `.vfox.toml`, `vfox.toml`, or `.tool-versions`, otherwise `~/.vfox`), one per line. You can add a project by hand.

It does not know the projects where neither command ran, versions that are only named in a command such as `vfox exec nodejs@18 -- npm test`, and what other users of a [shared `VFOX_HOME`](../guides/multi-user-sharing.md) select. Look through the list before you confirm.
:::

A known project whose directory or version file is gone keeps no version. `vfox prune` lists such projects, and forgets them when it removes versions. If one is on a drive that is not connected, connect the drive first.

## Lock <Badge type="tip" text=">= 1.1.2" vertical="middle" /> {#lock}

Record in `vfox.lock` what the versions in `.vfox.toml` were installed from: the plugin, the download URLs and the checksums.

**Usage**

```shell
vfox lock [--check] [--json]
```

**Options**

- `--check`: Compare the installed versions with `vfox.lock` and write nothing.
- `--json`: Output what is locked and what is installed for each tool as JSON.

`.vfox.toml` names a version. If its publisher replaces the download later, two machines can have different files under that name. `vfox.lock` keeps what the version stood for when it was locked. Commit it next to `.vfox.toml`.

```toml
# Written by `vfox lock`. Commit it next to .vfox.toml, and do not edit it by hand.
version = 1

[[sdk]]
name = "nodejs"
version = "20.11.0"

[[sdk.platform]]
os = "linux"
arch = "amd64"
plugin = "nodejs@0.5.6"

[[sdk.platform.source]]
name = "nodejs"
url = "https://nodejs.org/dist/v20.11.0/node-v20.11.0-linux-x64.tar.gz"
checksum = "sha256:9556262f6cd4c020af027782afba31ca6d1a37e45ac0b56cecd2d5a4daf720e0"
```

`vfox lock` reads `.vfox.toml` (or `vfox.toml`) in the current directory, and the receipt that `vfox install` left with each version. It downloads nothing and calls no plugin hook. If a version is not installed, or `.vfox.toml` only has part of its name such as `20`, it writes nothing and exits with `1`.

- `[[sdk]]` is a tool of `.vfox.toml`.
- `[[sdk.platform]]` is a platform that ran `vfox lock`. `plugin` is the plugin that installed the version there. Run it on each platform the project uses: the entries of the other platforms stay until the version in `.vfox.toml` changes. Entries of tools that `.vfox.toml` no longer has are removed.
- `[[sdk.platform.source]]` is a download, with one entry for the SDK and one for each package the plugin adds to it. `url` has no credentials and no query, and is left out for a local path. `checksum` is left out if the plugin gave none.

Some tools have no sources to record, and `vfox lock` says so:

- `system` and [linked](#link) versions are skipped, because `vfox` did not install them.
- A version without a receipt, or with one that `vfox doctor --adopt` wrote, gets an entry without sources. `vfox install --reinstall <sdk-name>@<version>` downloads it again and writes a full receipt.

In both cases, sources that another machine locked for the same version stay in the file.

While it works on `vfox.lock`, `vfox lock` keeps an empty `.vfox.lock.held` next to it, so that two runs do not overwrite each other. If a run is killed in that moment, the file stays and the next run stops after 30 seconds with its path: delete it if no `vfox` is running.

**Check**

`vfox lock --check` compares the installed versions with `vfox.lock` on the platform it runs on. Run it after `vfox install --all`, for example in a CI job. It writes nothing, downloads nothing and calls no plugin hook.

```shell
$ vfox lock --check
nodejs@20.11.0   checksum differs on linux/amd64
                 locked    sha256:9556262f6cd4c020af027782afba31ca6d1a37e45ac0b56cecd2d5a4daf720e0
                 installed sha256:0f3a5e3f6b3c0f1c1d1a7e0a9b1f3e6d5c4b3a29181706f5e4d3c2b1a0998877
Differs from vfox.lock on linux/amd64: 1 of 1 tool.
```

The exit status is `1` if a tool differs, else `0`. Each tool has one status, which `--json` prints as `status`:

| Status | Meaning | Exit status |
| :----- | :------ | :---------- |
| `ok` | The version, the plugin and every checksum are those in `vfox.lock` | 0 |
| `not-locked` | There is no `vfox.lock`, or it has no entry for this tool or this platform | 1 |
| `version` | `vfox.lock` has another version than `.vfox.toml` | 1 |
| `not-installed` | The locked version is not installed | 1 |
| `checksum` | A checksum differs, or a package is only in `vfox.lock` or only installed | 1 |
| `stale` | `vfox.lock` has a tool that `.vfox.toml` no longer has | 1 |
| `no-receipt` | There is nothing to compare for at least one package: no receipt or no locked source, or no checksum of the same type on both sides | 0, with a notice |
| `plugin` | The checksums are the same, but another version of the plugin installed them | 0, with a notice |
| `linked`, `system` | `vfox` did not install the version, so there is nothing to compare | 0, with a notice |

If a checksum differs, find out why before you accept it: `vfox install --reinstall <sdk-name>@<version>` downloads the version again, and `vfox lock` replaces the locked checksum with the installed one. URLs are not compared.

With `--json`, `vfox lock --check` prints both sides of each tool, and `vfox lock` prints what `vfox lock --check --json` would print right after it. A job that must not pass when nothing was compared can look for `no-receipt` there:

```json
{
  "sdks": [
    {
      "sdk": "nodejs",
      "required": "20.11.0",
      "status": "no-receipt",
      "locked": {
        "version": "20.11.0",
        "plugin": "nodejs@0.5.6",
        "sources": [
          {
            "name": "nodejs",
            "url": "https://nodejs.org/dist/v20.11.0/node-v20.11.0-linux-x64.tar.gz",
            "checksum": "sha256:9556262f6cd4c020af027782afba31ca6d1a37e45ac0b56cecd2d5a4daf720e0"
          }
        ]
      },
      "installed": {
        "version": "20.11.0",
        "sources": []
      }
    }
  ]
}
```

`required` is the version in `.vfox.toml`, `null` for `stale`. `locked` and `installed` are `null` where there is nothing. If `vfox lock` fails, or `vfox.lock` cannot be read, the reason is on stderr and there is no JSON.

::: warning What the lock does not do

- Without `--locked`, `vfox install`, `vfox use` and `vfox env` do not read `vfox.lock`, and `vfox lock --check` runs when the version is already installed. Use `vfox install --locked` <Badge type="tip" text=">= 1.1.2" vertical="middle" /> to enforce locked checksums before unpacking.
- It records the checksum the plugin gave, and cannot tell whether that one was right.
- `plugin` is the name and the version that the plugin gives itself, such as `nodejs@0.5.6`. A changed copy of the plugin that keeps both looks the same, because `vfox` records no checksum of the files of a plugin.
- `--check` compares what was recorded, not the files. It says nothing about files that changed after the installation. [`vfox doctor`](#doctor) looks for some of these changes.
- It does not tell Linux systems with different C libraries apart, such as Debian and Alpine.
- It covers `.vfox.toml` and `vfox.toml` in the current directory only, not the global or session scope, a parent directory, or a directory that only has a `.tool-versions`.

:::

## List

View all installed sdks.

**Usage**

```shell
vfox list [options] [<sdk-name>]

vfox ls [options] [<sdk-name>]
```

`sdk-name`: SDK name, if not passed, display all.

**Options**

- `--json` <Badge type="tip" text=">= 1.1.2" vertical="middle" />: Output the versions as JSON, for editors and other tools.

Versions registered with [`vfox link`](#link) are marked `(linked → <path>)`, and versions that have an [alias](#alias) show it: <Badge type="tip" text=">= 1.1.0" vertical="middle" />

```shell
$ vfox list java
-> 17.0.9-tem [alias: j17] <— current
-> 17-system (linked → /usr/lib/jvm/java-17-openjdk-amd64)
```

`<— current` marks the version that [`vfox current`](#current) reports, legacy version files such as `.nvmrc` included. No version is marked when the version asked for is not installed.

With `--json`, every added SDK is listed with its installed versions, in the order of the text output, and `null` where there is nothing to report: <Badge type="tip" text=">= 1.1.2" vertical="middle" />

```json
{
  "sdks": [
    {
      "sdk": "java",
      "versions": [
        {"version": "17.0.9-tem", "origin": "installed", "target": null, "resolved": null, "aliases": ["j17"]},
        {"version": "17-system", "origin": "linked", "target": "/usr/lib/jvm/java-17-openjdk-amd64", "resolved": null, "aliases": []}
      ]
    }
  ]
}
```

`origin` is `installed` or `linked`, and `target` is where a linked version leads to. `resolved` is set for a copy made with [`vfox install --as`](#install) <Badge type="tip" text=">= 1.1.1" vertical="middle" />: it is the version the copy was made of. An SDK without installed versions has `"versions": []`, and without any SDK added the output is `{"sdks": []}`; both exit with `0`. An SDK that is not known is an error, with exit status `1` and nothing on stdout. The JSON does not tell which version is current: [`vfox current --json`](#current) does.

## Link <Badge type="tip" text=">= 1.1.0" vertical="middle" /> {#link}

Use an SDK that is already on your machine as a version of `vfox`. That can be a JDK from your system package manager, one an IDE downloaded, or one a CI runner ships in its tool cache.

Nothing is downloaded or copied. `vfox` keeps a link to the directory, and the SDK stays where it is and stays its owner's: `vfox uninstall` removes the link only.

**Usage**

```shell
vfox link [options] <sdk-name>@<version> <path>

vfox ln <sdk-name>@<version> <path>

vfox link --detect [-y] <sdk-name>
```

`sdk-name`: SDK name. Its plugin must be added already.

`version`: The name to give the SDK. It is used exactly as written, for example `17.0.9`, `17-system` or `brew`. Use letters, digits, `.`, `_`, `+` and `-`; `latest` and `system` are not allowed, and neither is the name of an [alias](#alias) of the SDK.

`path`: The directory of the SDK, the one that holds `bin`.

**Options**

- `-f, --force`: Point an already linked version to a different directory. A version that `vfox` installed itself is never replaced.
- `--detect`: Ask the plugin to look for SDKs on this machine and link what it finds. The plugin must implement the [`Detect`](../plugins/create/howto.md#detect) hook. If another manager reports a link such as `current`, vfox links the directory it points to at detection time. To follow `current` across upgrades, pass its path to `vfox link` explicitly. <Badge type="tip" text=">= 1.1.2" vertical="middle" />
- `-y, --yes`: With `--detect`, link everything that was found without asking.

**Examples**

```shell
vfox link java@17-system /usr/lib/jvm/java-17-openjdk-amd64
vfox use java@17-system

# Nothing is downloaded for a version that is linked
vfox install java@17-system

# Where is it?
vfox info --format "{{.Home}}" java@17-system

# Removes the link, not the JDK
vfox uninstall java@17-system
```

::: tip The plugin has a say
`vfox link` asks the plugin whether the directory looks like one of its SDKs: the directories the plugin puts on `PATH` inside the SDK must exist and hold commands. If none of them is inside the SDK, any directory on `PATH` that holds commands is accepted. Otherwise the link is refused and says why.
:::

## Alias <Badge type="tip" text=">= 1.1.0" vertical="middle" /> {#alias}

Give an installed version a short name of your own.

**Usage**

```shell
vfox alias set <sdk-name> <alias> <version>
vfox alias list [--json] [<sdk-name>]
vfox alias unset <sdk-name> <alias>
```

**Options**

- `--json` <Badge type="tip" text=">= 1.1.2" vertical="middle" />: For `alias list`, output the aliases as JSON, for editors and other tools.

**Examples**

```shell
vfox alias set java j17 17.0.9-tem
vfox use java@j17
```

With `--json`, `vfox alias list` prints the aliases in the order of the text output, by SDK and then by alias:

```json
{
  "aliases": [
    {"sdk": "java", "alias": "j17", "version": "17.0.9-tem"}
  ]
}
```

Without any alias, the output is `{"aliases": []}` and the exit status is `0`, as for the text output.

::: tip Aliases stay on your machine
Aliases are stored in your `config.yaml` and are resolved only for what you type on the command line: `use`, `uninstall`, `info`, `exec`, `doctor`, `include-path` and `lib-path`. `vfox use -p java@j17` writes the real version into `.vfox.toml`, so the file keeps working for teammates who do not have the alias.
:::

A version that is installed under the same name always wins over an alias, so `alias set` refuses such a name. `vfox link` and `vfox install --as` refuse such a name too, so that no installation hides an alias without a word. Uninstalling a version removes the aliases that name it.

A leading `v` in a version you type (`v20.1.0` for `20.1.0`) is dropped only when no installed version and no alias is called what you typed. So an alias, like a [linked](#link) version, may start with a `v`.

## Doctor <Badge type="tip" text=">= 1.1.0" vertical="middle" /> {#doctor}

Check `vfox` and the installed SDKs for problems.

**Usage**

```shell
vfox doctor [options] [<sdk-name>[@<version>]]
```

**Options**

- `--json`: Output the findings as JSON.
- `--report`: Print the environment that a bug report needs before the findings: the `vfox` version and path, the system, the shell, the directories and config files in use, `path.mode`, the added plugins, the current versions and `PATH`. The home directory is shown as `~`, and of a proxy, registry or GitHub mirror only whether one is set. Read the output before you paste it into an issue, since `PATH` and directory names can hold private words. With `--json`, the same items are under `environment`, also when the SDK cannot be checked; the reason is then under `error`. Cannot be used with `--adopt`. <Badge type="tip" text=">= 1.1.2" vertical="middle" />
- `--ignore <finding-id>[:<sdk>[@<version>]]` <Badge type="tip" text=">= 1.1.1" vertical="middle" />: Ignore a finding for this run, in addition to [`diagnostics.ignore`](../guides/configuration.md#diagnostics-settings). Can be repeated. A program that runs `vfox` without an activated shell can use `vfox doctor --json --ignore path.not-activated`.
- `--adopt`: Write a receipt for versions installed before `vfox` kept them, taking their current state as the one to compare against later.

`vfox` writes a small receipt (`.vfox-receipt.json`) into the directory of every version it installs or links. It records where the version came from, the [attributes](../guides/quick-start.md#tool-attributes) it was installed with <Badge type="tip" text=">= 1.1.2" vertical="middle" /> and, if the plugin implements [`Fingerprint`](../plugins/create/howto.md#fingerprint), the facts that identify it.

| Finding                   | Level   | Meaning                                                                                                                  |
| :------------------------ | :------ | :----------------------------------------------------------------------------------------------------------------------- |
| `path.shadowed`           | warn (info if in `path.preserve` or an active virtualenv or conda directory) | A command of the SDK is not the one that runs, because another executable sits earlier in `PATH` (a pnpm-installed `node`, a system JDK …) |
| `path.not-activated`      | error (warn on Windows) | `vfox activate` is not set up in this shell                                                                              |
| `path.unusable` <Badge type="tip" text=">= 1.1.1" vertical="middle" /> | error (warn if the path of the `vfox` executable cannot be determined) | A directory `vfox` needs (`~/.vfox/tmp`, `~/.vfox/sdks`, or the working directory) cannot be used or created             |
| `scope.shadowed` <Badge type="tip" text=">= 1.1.2" vertical="middle" /> | warn    | The version `vfox use` just selected is not the one that runs in this directory, because a closer scope selects another (Project > Session > Global). Only `vfox use` and `vfox install --use` print it, `vfox doctor` does not |
| `sdk.drift`               | warn (info for a linked version) | The SDK was modified in place since it was installed (for example `flutter upgrade`). Fix: `vfox install --reinstall <sdk>@<version>` |
| `sdk.fingerprint-failed`  | warn    | The plugin's `Fingerprint` hook failed, so the version could not be compared with the facts recorded when it was installed (see `sdk.drift`) |
| `sdk.link-dangling`       | error   | The directory a linked version points to is gone                                                                         |
| `sdk.payload-empty`       | error (warn if the directory exists but holds no command) | The directories the plugin puts on `PATH` inside the SDK do not exist or hold no command; directories you added yourself, such as the `bin` of a GOPATH, count only when none is inside the SDK                                               |
| `sdk.envkeys-failed`      | error   | The plugin could not say what to put in the environment                                                                  |
| `sdk.legacy-parse-failed` <Badge type="tip" text=">= 1.1.2" vertical="middle" /> | warn    | The plugin could not parse a legacy project version file, such as `.nvmrc`, or the file is not a regular file. The message names the file and the first line of the error; `vfox --debug doctor` shows the full plugin error. |
| `config.unreadable` <Badge type="tip" text=">= 1.1.2" vertical="middle" /> | error | A version file (`.vfox.toml`, `vfox.toml`, or `.tool-versions`) in the global, session, or project scope could not be read or parsed. Each unreadable file is reported with its scope, absolute path, and reason. Only the bare ID can be ignored with `diagnostics.ignore` or `--ignore`. |
| `sdk.install-interrupted` | warn    | An installation was interrupted                                                                                          |
| `sdk.not-installed` <Badge type="tip" text=">= 1.1.2" vertical="middle" /> | warn    | The version your project (`.vfox.toml` or a legacy version file), session or global settings ask for first is not installed, so `vfox env` falls back to another one or to none. Fix: `vfox install <sdk>@<version>`, or `vfox install --all` if the tool has [attributes](../guides/quick-start.md#tool-attributes) in `.vfox.toml`, which a typed version does not get. `vfox env` matches the version as written, while install resolves `latest` and a partial version such as `22` to a full version and drops the `v` of `v1.0.0` (not of a name such as `vendor`), so for these the version file must name the version install put there; when it is already installed, no install is suggested. That is also the case for a version that install renamed, such as `21.0.5-tem` installed as `21.0.5+11-tem`, which doctor finds through the receipt. A version such as `8.10` may be a release of its own, so for it the install stays the fix and an installed `8.10.2` is offered as an alternative. Copies made with `vfox install --as` are left out, as by `vfox use`. A broken version on disk, such as a dangling link, gets only its own finding. A version that is not a usable version name, such as a range or one holding `;`, `$(`, a newline or an escape sequence, is shown quoted in the message only, with no fix, since the project file that holds it may come from anyone. Doctor does not run the plugin's `PreUse` hook to match versions. `system` is not reported, since vfox installs nothing for it |
| `sdk.dependency-unselected` <Badge type="tip" text=">= 1.1.2" vertical="middle" /> | warn  | The plugin of an SDK in use declares that it [`depends`](../plugins/create/howto.md#depends) on another one, and nothing selects a version of that one, or its plugin is not added. Fix: `vfox install <sdk>@<version>`, then `vfox use <sdk>@<version>` |
| `sdk.no-receipt`          | info    | Installed before receipts existed, so changes to it cannot be detected (`vfox doctor --adopt`)                            |
| `sdk.unverified` <Badge type="tip" text=">= 1.1.2" vertical="middle" /> | info    | Installed without verifying a checksum for a source with a `url`                                                          |
| `sdk.plugin-missing`      | warn    | Versions are installed but the plugin is not added                                                                       |
| `plugin.incompatible`     | warn    | The plugin needs a newer `vfox`                                                                                          |
| `plugin.load-failed` <Badge type="tip" text=">= 1.1.2" vertical="middle" /> | error   | The plugin is added but does not load, so `vfox` leaves the SDK out                                                      |
| `alias.dangling`          | warn    | An alias names a version that is not installed                                                                           |

`path.shadowed` is checked for the version your shell uses, which is the one `vfox env` puts on `PATH`: the first installed version among those your project, session and global settings ask for. Name a version, as in `vfox doctor java@17`, to check that one instead. A command that is the very file the SDK provides, such as a symlink to a [linked](#link) installation, is not a shadow.

The exit status is `1` when an error was found that is not ignored, or when the version you name is not installed.

After `vfox use`, `vfox` runs the fast checks for the version it just selected by itself and prints the warnings. <Badge type="tip" text=">= 1.1.0" vertical="middle" /> See [Diagnostics Settings](../guides/configuration.md#diagnostics-settings) to switch that off or to silence single findings.

## Current

View the current version of the SDK.

**Usage**

```shell
vfox current [options] [<sdk-name>]
vfox c
```

**Options**

- `--json` <Badge type="tip" text=">= 1.1.1" vertical="middle" />: Output the versions as JSON, for editors and other tools.
- `--long` <Badge type="tip" text=">= 1.1.2" vertical="middle" />: Show the scope and the file that select each version.

The current version of an SDK is the version your project, session and global settings ask for first, project first, when it is installed. The project's legacy version files, such as `.nvmrc`, count for the SDKs that `.vfox.toml` does not name, as they do for `vfox env`. <Badge type="tip" text=">= 1.1.1" vertical="middle" /> A version counts as installed only under its own name: `"1"` is not installed when only `1.0.0` is. A blank version (empty, or only spaces) configures nothing, so the scope below it decides. Version files that cannot be read configure nothing either.

Earlier versions of `vfox current` did not read legacy version files and stopped at a blank version, which changes three cases: <Badge type="tip" text=">= 1.1.1" vertical="middle" />

- A legacy file that asks for an installed version now makes that version current, where `vfox current` used to show the global version.
- A legacy file that asks for a version that is not installed now gives `N/A` with that version, where `vfox current` used to show the global version.
- A blank version above a configured one now passes on to that version, where `vfox current` used to show `N/A`: when that version is installed it is current, and when it is not, `vfox current` shows `N/A` with that version and its scope, such as `alpha -> N/A (2.0.0 in global scope, not installed)`.

When the version asked for is not installed, `vfox current` shows it with its scope: <Badge type="tip" text=">= 1.1.1" vertical="middle" />

```shell
$ vfox current
ninja -> N/A (1.11.1 in project scope, not installed)
$ vfox current ninja
no current version of ninja (1.11.1 in project scope, not installed)
```

With `--long`, each version comes with its scope and the file to edit:

```shell
$ vfox current --long
golang -> 1.23.0 (global, /home/user/.vfox/.vfox.toml)
java -> N/A (21 in project scope, not installed, /home/user/app/.vfox.toml)
nodejs -> 22.1.0 (project, /home/user/app/.nvmrc)
ruby -> N/A
```

With `--json`, every added SDK is listed, with `null` where there is nothing to report: <Badge type="tip" text=">= 1.1.1" vertical="middle" />

```json
{
  "sdks": [
    {"sdk": "ninja", "required": "1.11.1", "scope": "project", "source": "/home/user/app/.vfox.toml", "installed": false, "active": "1.12.1"}
  ]
}
```

`required` is the version asked for first and `scope` where it is set (`project`, `session` or `global`). `source` <Badge type="tip" text=">= 1.1.2" vertical="middle" /> is the absolute path of the file that sets it: a `.vfox.toml`, a `vfox.toml`, a legacy version file such as `.nvmrc`, or a `.tool-versions` that is not migrated to `.vfox.toml` yet. `installed` tells whether `required` is installed, and `active` is the version `vfox env` puts on `PATH`: the first installed version among those asked for. Without any SDK added, the output is `{"sdks": []}`.

When the version asked for first is `system`, `vfox current` shows `system`, and with `--json` it reports `"required": "system"`, `"installed": false` and `"active": null`; this counts as a current version. <Badge type="tip" text=">= 1.1.2" vertical="middle" />

The exit status is `1` when the named SDK has no current version, with or without `--json`. Listing every SDK exits with `0`, also when version files cannot be read.

## Env

Print the environment of the SDKs in use. `vfox activate` sets up your shell to call it, so you rarely run it yourself.

**Usage**

```shell
vfox env --json
```

**Options**

- `--json`: Output the environment as JSON, for editors and other tools: `paths` lists the directories the SDKs put on `PATH`, and `sdks` the variables of each SDK.

For each SDK, `vfox env` uses the first installed version among those your project, session and global settings ask for, project first. The project's legacy version files, such as `.nvmrc`, count for the SDKs that `.vfox.toml` does not name. A version that is configured but not installed is skipped in favor of the next one. With `--json`, each path is inside the installation directory of its version, such as the `bin` directory under it.

## Include and lib paths <Badge type="tip" text=">= 1.1.1" vertical="middle" /> {#include-and-lib-paths}

Print the `include` or `lib` directory of an installed SDK version, as its plugin reports it. Build tools can use the output directly: the path is the only thing written to standard output, and whatever a plugin or `--debug` prints goes to standard error.

**Usage**

```shell
vfox include-path <sdk-name>[@<version>]
vfox lib-path <sdk-name>[@<version>]
```

Without `@<version>`, the version that `vfox env` puts on PATH in the current directory is used: the highest-priority version set for the SDK that is installed. The command fails if no installed version is set there, if the version named is not installed, if the plugin reports no such directory, or if the directory is not on disk. See [Paths](../plugins/create/howto.md#paths) for how a plugin reports them.

In a command run by [`vfox exec`](#exec), such as `vfox exec python@3.12.3 -- make`, the SDKs `exec` names resolve to the versions it selected instead of the configured ones, also in an `exec` run by that command that does not name them. This lasts until a shell started by that command activates `vfox` again. <Badge type="tip" text=">= 1.1.1" vertical="middle" />

```shell
include_dir=$(vfox include-path python) &&
  lib_dir=$(vfox lib-path python) &&
  cc app.c -I"$include_dir" -L"$lib_dir" -o app
```

## Cd

Launch a shell in the `VFOX_HOME` or SDK directory.

**Usage**

```shell
vfox cd [options] [<sdk-name>]
```

`sdk-name`: SDK name, if not passed, default `VFOX_HOME`.

With an SDK name, the shell starts in the directory of the version that [`vfox current`](#current) reports. When a legacy version file such as `.nvmrc` names a version that is not installed, `vfox cd` opens the installed version that `vfox env` falls back to and says so on stderr. When the file says `system`, which has no directory, it opens the version your session or global settings select, with the same notice.

**Options**

- `-p, --plugin`: Launch a shell in the plugin directory.

## Migrate <Badge type="tip" text=">= 1.1.1" vertical="middle" /> {#migrate}

Move the SDKs in the current install root to a new directory and record that directory as `storage.sdkPath`.

**Usage**

```shell
vfox migrate <path>
```

`path`: Directory that becomes the install root. `vfox` creates it when it does not exist.

The current install root is `storage.sdkPath` when that is set, and `$VFOX_HOME/cache` otherwise. `vfox migrate` moves only SDK directories managed by `vfox` (directories containing `v-*` version directories or `vfox` install metadata/lock files) and refuses if the root contains any other files or directories. It also refuses while an SDK installation lock is held. Plugins, `config.yaml`, and the `sdks` link directory stay where they are.

`vfox migrate` retargets directory links in the global scope (`sdks`), the invoking project's `.vfox/sdks`, and session directories under the tmp directory in your vfox home (for example `~/.vfox/tmp`), as well as the current session directory that `__VFOX_CURTMPPATH` names when it is outside that tmp directory, and absolute symlinks inside the moved SDKs that point into the old root. Links in other projects are not retargeted; in other projects, rerun `vfox use` to relink. The old root is left with a marker file (`.vfox-migrated`) naming the root it was moved to. A root can be moved more than once, so the markers form a chain that is followed to its end. A vfox command that still resolves a moved root (one that read the config before the migration, or one whose `storage.sdkPath` names a moved root) refuses to install, uninstall or link there, names the root `storage.sdkPath` points to and says `storage.sdkPath` has to name the final root, the one at the end of the chain. A version added with [`vfox link`](#link) stays a link to the directory it was linked from.

`vfox migrate <path>` moves the current install root and sets `storage.sdkPath`. `vfox config storage.sdkPath` only changes the setting.

While a migration is running, `vfox` writes `.vfox-migrating-to` in the old root naming the destination (and `.vfox-migrating` in the destination) and removes both once the migration finishes or rolls back cleanly. If a migration is interrupted before it finishes (for example, killed with `SIGKILL`), `.vfox-migrating-to` remains in the old root. While it is present, `vfox` refuses `install` (including `--reinstall` and `--as`), `link`, `doctor --adopt`, and `migrate` to a different destination so new entries do not land in a half-migrated root or strand already-moved SDKs, and refuses `vfox remove` for an SDK whose installations were already moved to the destination until the migration is finished; `vfox use`, `vfox uninstall`, and `vfox remove` for SDKs still in the old root stay allowed so you can keep using SDKs still in the old root or remove a conflicting entry. Rerun `vfox migrate <path>` with the recorded destination to resume and finish the migration, or if the destination is gone and the old root is still complete, remove `.vfox-migrating-to` from the old root to abandon it.

When `VFOX_HOME` is set to a directory other than your own user vfox home (`~/.vfox` or `~/.version-fox`) and your own `config.yaml` does not set `storage.sdkPath`, `vfox migrate` refuses, because it only updates your user `config.yaml` and not `$VFOX_HOME/config.yaml`. Move that install root by hand and set `storage.sdkPath` in `$VFOX_HOME/config.yaml` instead.

<Badge type="tip" text=">= 1.1.2" />

After the move and configuration commit, vfox calls the optional [`PostMigrate`](../plugins/create/howto.md#postmigrate) hook for moved installations to repair paths stored inside files. Linked versions are skipped. A failing hook prints a warning and the reinstall command; the move stays committed and remaining versions are still repaired. A successful hook with a receipt refresh error prints a separate warning, without a reinstall command. If a hook was interrupted after the commit, reinstall that version.

## Upgrade

Upgrade `vfox` to the latest version.

On Linux and macOS, the upgrade replaces the `vfox` binary in place, so it needs write access to the directory that holds it. If `vfox` is installed in a system directory such as `/usr/local/bin`, run it with `sudo`, for example `sudo /usr/local/bin/vfox upgrade`.

**Usage**

```shell
vfox upgrade
```

Before it replaces anything, `vfox upgrade` compares the SHA-256 of the archive with the `checksums.txt` of the release. <Badge type="tip" text=">= 1.1.2" vertical="middle" /> When [cosign](https://docs.sigstore.dev/cosign/system_config/installation/) 2.4.2 or later is on `PATH`, it also checks that the vfox release workflow signed that `checksums.txt`, and stops if the check fails. An older cosign cannot read the signature, which stops the upgrade too. Without cosign, vfox prints that the signature was not checked. cosign can need network access to Sigstore, and it does not use the proxy from the vfox configuration. <Badge type="tip" text=">= 1.1.2" vertical="middle" />

Releases from v1.0.10 on have a signature file, `checksums.txt.sigstore.json`, and are refused when it is missing. <Badge type="tip" text=">= 1.1.2" vertical="middle" /> `vfox upgrade` also refuses v1.0.8 and older, which are not signed this way. To check a download by hand, see [Check a Download](../guides/quick-start.md#check-download).

<Badge type="tip" text=">= 1.1.2" vertical="middle" /> When the latest release is older than the running version, for example when a configured mirror lags behind, `vfox upgrade` leaves `vfox` unchanged and says so instead of installing the older release. v1.1.1 still installs it.

## Exec <Badge type="tip" text=">= 1.0.0" vertical="middle" /> {#exec}

Execute a command in a vfox managed environment.

**Usage**

```shell
vfox exec <sdk-name>[@<version>]... -- <command> [args...]

vfox exec <sdk-name>[@<version>] <command> [args...]

vfox exec -- <command> [args...]

vfox x <sdk-name>[@<version>]... -- <command> [args...]

vfox x <sdk-name>[@<version>] <command> [args...]

vfox x -- <command> [args...]
```

`sdk-name`: SDK name

`version`[optional]: Specify the version to use. If not provided, uses the version configured in the current scope.

For a single SDK, `--` is optional unless `<command>` or its arguments contain `--`: flags after `<command>` (such as `--version` or `--help`) are passed directly to `<command>`, except a trailing `--generate-shell-completion` probe. Any `vfox` flags for `exec` itself (`--help`/`-h`/`-help` and `--debug`/`-debug`) must come before `<sdk-name>` (`--debug`/`-debug` are also accepted right after the SDK specs and before `<command>` or `--`); `-v`, `-V`, and `--version` are root flags—use `vfox --version` to print the `vfox` version. In both the `--` and non-`--` forms, `vfox` intercepts a trailing `--generate-shell-completion` with empty output instead of running `<command>`, so the `--` form no longer lets `<command>` answer completion probes. A tool that itself needs the `--generate-shell-completion` flag can be invoked through a shell, for example `vfox exec <sdk> sh -c '<tool> --generate-shell-completion'`.

The first `--` always separates SDK specs from `<command>`, so anything before the first `--` is read as an SDK spec. Multiple SDKs require `--` before `<command>`, and if `<command>` itself takes `--`, place `--` before `<command>` (for example, `vfox exec nodejs@24.14.0 -- npm run build -- --watch`). <Badge type="tip" text=">= 1.0.7" vertical="middle" /> Multiple SDKs are merged from left to right, and the leftmost SDK has higher priority when PATH or environment variables overlap. When a command run by `exec` runs `exec` again, the SDKs of the first one that the second does not name stay on `PATH`, behind its own. <Badge type="tip" text=">= 1.1.1" vertical="middle" />

Without an SDK spec, `vfox exec -- <command>` <Badge type="tip" text=">= 1.1.2" vertical="middle" /> runs with every SDK the version files configure: the Global, Session and Project files and the project's legacy version files, in the order and with the precedence `vfox env` reads them. Each SDK uses the version its highest-priority scope names, as `vfox exec <sdk-name>` without a version does, and one set to `system` is left to `PATH`. A configured version that is not installed, or an SDK whose plugin is not added, fails the command with exit status 1 and installs or adds nothing; when no SDK is configured, the error names `vfox use`. A version from a legacy version file is the exception: when it is not installed under that name, `exec` runs the installed version and says which on stderr only if a lower-priority scope names an installed version or the file's version stands for one that is installed (`20` for `20.19.5`), and fails as above otherwise; the tip on legacy version files below describes it. A tool whose version is blank is left out, also when the entry has attributes and no `version`, as `vfox env` leaves it out.

When the plugin of an SDK declares that it [`depends`](../plugins/create/howto.md#depends) on others, `exec` adds those behind the SDKs you name, in the version `vfox env` would use here. It installs none of them: when no installed version is in effect, it says so on stderr and runs the command. A dependency set to `system` is left to `PATH`. <Badge type="tip" text=">= 1.1.2" vertical="middle" />

`command`: The command to execute

On Unix, a bare command name is searched for in PATH order, skipping directories and files the current user cannot execute, including files in the selected SDKs. For example, a non-executable `node` in an SDK's `bin` directory does not prevent an executable `node` later on PATH from being used. Explicit paths such as `./node` are checked directly and do not fall back to PATH.

`args`: Arguments to pass to the command

**Description**

The `exec` command allows you to temporarily execute commands in a specified SDK environment without modifying your current scope configuration. This is particularly useful for:

- **IDE Integration**: Use project-specific SDK versions in IDEs like VS Code
- **Script Execution**: Use specific SDK versions in CI/CD or build scripts
- **Temporary Testing**: Test code with different SDK versions

On Unix, `exec` replaces vfox with the command once the environment is ready, so the command has the PID vfox had and receives `SIGTERM`, `SIGHUP`, `SIGINT` and `SIGQUIT` directly, once, with the exit status it would have without vfox. A `SIGHUP` or `SIGINT` that vfox inherited as ignored stays ignored for the command, as under `nohup` or for a background job. An inherited ignore for `SIGQUIT`, `SIGTERM`, `SIGUSR1`, `SIGUSR2` or `SIGALRM` is lost, because the Go runtime installs its own handler for those five. If the command cannot be started, `exec` reports the error and exits. On Windows, `exec` handles `os.Interrupt`, waits for the command to finish, and returns its exit status. <Badge type="tip" text=">= 1.1.2" vertical="middle" />

::: tip Non-Interactive Environments

For Docker, CI/CD, and other non-interactive shells, prefer `vfox exec` instead of relying on `vfox activate`.

`activate` integrates vfox through shell hooks, while `exec` prepares the SDK environment explicitly for the subprocess you are running.

```shell
vfox exec nodejs@24.14.0 -- npm install -g pnpm
vfox exec nodejs@24.14.0 -- bash -lc 'node -v && npm -v'
```

:::

::: warning Windows Batch Shims (`.cmd` / `.bat`) <Badge type="tip" text=">= 1.1.1" vertical="middle" />

On Windows, when the resolved target is a batch file (`.cmd` or `.bat`, such as `npm.cmd`), `vfox exec` quotes paths and arguments for `cmd.exe` so characters like `&`, `|`, `<`, `>`, `(`, `)`, `^`, and spaces pass through safely. Paths or arguments containing characters that `cmd.exe` quoting cannot protect (`%`, `!`, `"`, `CR`, `LF`, `NUL`) are refused before launching. To pass those characters, invoke the underlying `.exe` directly (for example `node`), run the script through `powershell` or `sh`, or call the underlying CLI entry script directly.

:::

**Examples**

```shell
# Execute command with specified version
vfox exec nodejs@20.9.0 -- node -v

# Execute command with multiple SDKs
vfox exec nodejs@24.14.0 golang@1.25.6 -- npm install -g @qwen-code/qwen-code@latest

# Run build in maven environment
vfox exec maven@3.9.1 -- mvn clean install

# Use alias x (short for exec)
vfox x maven@3.9.1 -- mvn clean

# Run a command with the SDKs the version files configure
vfox exec -- npm test

```

::: tip IDE Integration

In VS Code, you can use the `exec` command to ensure your project uses the correct SDK version. For example, configure in `.vscode/tasks.json`:

```json
{
  "version": "2.0.0",
  "tasks": [
    {
      "label": "Run with Node.js",
      "type": "shell",
      "command": "vfox",
      "args": ["x", "nodejs@20", "--", "node", "${file}"]
    }
  ]
}
```

:::

::: tip Auto Install

If the specified version is not installed, `exec` will automatically install it. A name such as `stable` stands for the release the plugin resolves it to now, not for [the version that was installed as it](#installed-as).

:::

::: tip Legacy version files <Badge type="tip" text=">= 1.1.1" vertical="middle" />

When no version is given, `exec` reads the project's version files the way `env`, `activate` and `doctor` do, including legacy files such as `.nvmrc`. If such a file names a version that is not installed under that exact name (`20` while `20.19.0` is installed, or an `lts/*` range), `exec` runs the installed version of a lower-priority scope, as `env` does, and says on stderr which version runs instead. When no lower-priority scope asks for an installed version, `exec` runs the installed version the file's version stands for, the way a typed version resolves: `20` runs an installed `20.19.5`, `v2` runs an installed `2.0.0` or a linked `v2.0.0`, and a range runs the version the plugin resolves it to, with the same line on stderr. When nothing installed matches, `exec` stops. Where the file holds text that looks like a version it names the `vfox install` command, and says in the same message that an install that fails, or an `exec` that still does not run it, means installing a version and writing it in the file; where a version is installed, the message names those versions to write instead. Text that is not a version gets no command, only that second way out: the command is named only when the text is made of letters, digits, `.`, `+`, `-` and `_`, contains a digit and has no `x` part, with `lts/*` as the one exception. A range such as `>=18`, a name such as `default`, or text carrying a shell metacharacter such as `20;id` therefore never appears in a command the message suggests. The `lts/*` command is quoted (`vfox install "nodejs@lts/*"`), because its asterisk is a glob in zsh and fish. A version set in `.vfox.toml` is used as written: `exec` fails rather than run a different version, and an alias in a version file is not resolved either.

:::

::: warning Environment Variables

The `exec` command sets the correct environment variables (such as PATH, JAVA_HOME, etc.) in a subprocess, but does not affect your current Shell session.

:::

## Shell completion {#completion}

With the completion script of Bash, Zsh, Fish <Badge type="tip" text=">= 1.0.13" vertical="middle" /> or PowerShell loaded, Tab completes the commands and flags of `vfox`, and the SDKs a command takes: <Badge type="tip" text=">= 1.1.2" vertical="middle" />

| Command | What Tab offers |
|---|---|
| `use` | SDKs with an installed version, their installed versions and aliases, and `<sdk>@system` |
| `exec` | SDKs with an installed version, their installed versions and aliases |
| `install` <Badge type="tip" text=">= 1.1.2" vertical="middle" /> | Added plugins, the versions `vfox search <sdk>` last found, and `<sdk>@latest` |
| `uninstall` | Installed versions and aliases |
| `info`, `doctor`, `include-path`, `lib-path` | Added plugins, installed versions and aliases |
| `unuse`, `list`, `current`, `search`, `latest`, `cd`, `update`, `remove`, `prune`, `link`, `alias set`, `alias list`, `alias unset` | Added plugins |

For example, `vfox use nodejs@` and Tab lists the installed versions of Node.js.

<Badge type="tip" text=">= 1.1.2" vertical="middle" /> `use`, `install`, `uninstall`, `unuse`, `remove` and `prune` take several SDKs, and Tab completes each of them. For the other commands it completes the first argument only.

Tab only offers what is on this machine: it runs no plugin and fetches nothing. For `install`, it offers versions only while the result of `vfox search <sdk>` is [cached](../guides/configuration.md#cache-settings). It does not offer plugins that are not added yet. A version whose name holds anything but letters, digits, `.`, `_`, `+` and `-` is left out.
