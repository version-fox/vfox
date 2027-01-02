# Plugins

Plugins are how `vfox` knows to handle different tools like `Node.js`, `Java`, `Elixir` etc.

See [Creating Plugins](../plugins/create/howto.md) for the plugin API used to support more tools.

## Available

View all available plugins.

**Usage**

```shell
vfox available
```

Use `vfox available --long` to include descriptions from the registry when present. <Badge type="tip" text=">= 1.1.2" vertical="middle" />

## Add

Add a plugin from the official repository or a custom source.

**Usage**

```shell
vfox add <plugin-name> [<plugin-name>...]
vfox add --alias <alias> <plugin-name>
vfox add --source <url-or-path> [--alias <alias>] [<plugin-name>]
vfox add --replace [--source <url-or-path>] [--alias <alias>] [<plugin-name>]
vfox add --link <dir> [<plugin-name>]
```

`plugin-name`: Plugin name, such as `nodejs`. You can install multiple plugins at once, separated by spaces.

Plugin names are lower case: a name with capital letters, whether given as `plugin-name`, with `--alias` or in the plugin itself, is added in lower case, so `vfox add --alias Node nodejs` adds `node`.

A plugin that is already added is refused, unless you pass `--replace` <Badge type="tip" text=">= 1.1.2" vertical="middle" /> or it does not load (`vfox doctor` reports it as `plugin.load-failed`). Adding a plugin that does not load again under the same name replaces it and keeps the installed versions and the selected version, while `vfox remove` deletes them. A plugin whose directory is a link is not replaced.

**Options**

- `--alias`: Set the plugin alias. A plugin added under an alias is an SDK of its own: its links and `PATH` entries are named after the alias, so it can be used next to the same plugin added under another name. The main runtime is linked as `sdks/<alias>`, and each additional runtime the plugin installs as `sdks/<alias>.<addition>`. This also applies to a plain rename: after `vfox add --alias node nodejs`, the link is `sdks/node`, not `sdks/nodejs`.
- `-s, --source`: Install a plugin from a `.lua` file or `.zip` archive. Pass a local file path (not a `file://` URL) or an HTTP or HTTPS URL. The extension must be lowercase. A directory cannot be installed directly; use `--link` for that, or run its tests with `vfox plugin test <dir>`.
- `--replace`: Replace the plugin if it is already added, with the copy from the registry or from `--source`, and with an older, equal or newer plugin version. Installed and linked versions, selected versions and version aliases are kept. If the new plugin cannot be downloaded or validated, the old one stays. An older plugin may not understand what a newer one installed. <Badge type="tip" text=">= 1.1.2" vertical="middle" />
- `--link`: Use the plugin in a directory in place, through a link in the plugin directory (a junction on Windows). <Badge type="tip" text=">= 1.1.2" vertical="middle" /> The plugin is added under `plugin-name`, or under its own name without one. See [Link a plugin checkout](#link-a-plugin-checkout).

::: warning
`--alias`, `--source` and `--replace` are not supported when adding multiple plugins. Passing multiple plugin names exits non-zero if any plugin fails to add.
:::

**Examples**

**Install plugin from the official repository**

```shell
vfox add --alias node nodejs

vfox add golang java nodejs
```

**Install custom plugin**

```shell
vfox add --source https://github.com/version-fox/vfox-nodejs/releases/download/v0.0.5/vfox-nodejs_0.0.5.zip custom-node
```

**Go back to an older plugin and keep the installed versions** <Badge type="tip" text=">= 1.1.2" vertical="middle" />

```shell
vfox add --replace --source https://github.com/version-fox/vfox-nodejs/releases/download/v0.0.5/vfox-nodejs_0.0.5.zip nodejs
```

### Link a plugin checkout <Badge type="tip" text=">= 1.1.2" vertical="middle" /> {#link-a-plugin-checkout}

```shell
vfox add --link ./vfox-nodejs
vfox add --link ./vfox-nodejs node-dev
```

`vfox` reads a linked plugin from the directory you give, so an edit applies on the next command. The result of `vfox search` is not cached for it, and `vfox` writes nothing to the directory.

- The plugin has to load and to support this version of `vfox`, otherwise nothing is linked.
- On Windows, a directory on a network drive or share cannot be linked.
- A plugin of the same name that is already added is refused, also one that does not load. Remove it first.
- `--link` cannot be combined with `--source`, `--alias` or `--replace`.
- `vfox remove` deletes the link and the installed versions, and leaves the directory as it is.
- When the directory is moved or deleted, the plugin does not load, and `vfox doctor` reports it as `plugin.load-failed`.

## Info

View the SDK information installed locally.

**Usage**

```shell
vfox info <plugin-name>
vfox info <plugin-name>@<version>
vfox info [options] <plugin-name>
```

`plugin-name`: Plugin name, such as `nodejs`.
`version`: Specific version of the plugin, or the [name it was installed as](./core-commands.md#installed-as), such as `stable`.

**Options**

- `-f, --format`: Format the output using the given Go template. Available fields:
  - For plugin info: `Name`, `Version`, `Homepage`, `InstallPath`, `Description`; `License`, `MinRuntimeVersion`, `LegacyFilenames`, `Notes`, `ShadowHints`, `Hooks` <Badge type="tip" text=">= 1.1.2" vertical="middle" />
  - For version info: `Name`, `Version`, `Path`; `Home`, `Origin`, `Target` <Badge type="tip" text=">= 1.1.0" vertical="middle" />
- `--json`: Output as JSON. <Badge type="tip" text=">= 1.1.0" vertical="middle" /> For a plugin it has `name`, `version`, `homepage`, `installPath` and `description`, plus `license`, `minRuntimeVersion`, `legacyFilenames`, `notes`, `shadowHints` (`match`, `message`, `url`) and `hooks`. <Badge type="tip" text=">= 1.1.2" vertical="middle" /> For a version it adds the environment the plugin sets up and the receipt `vfox` keeps.

For a plugin, `Hooks` lists the optional [hooks](../plugins/create/howto.md) it implements: `PostInstall`, `PreUse`, `ParseLegacyFile`, `PreUninstall`, `Fingerprint`, `Detect`, `Paths` and `PostMigrate`. The text output shows `License`, `Min vfox`, `Legacy` and `Hooks` when they have a value. <Badge type="tip" text=">= 1.1.2" vertical="middle" />

For a version, `Home` is the main runtime directory of the SDK, the one to point `JAVA_HOME` and the like at. `Path` is the directory that holds it (the version directory) and is kept as it always was. `Origin` is `installed` or `linked` (see [`vfox link`](./core-commands.md#link)), and `Target` is the directory a linked version points to.

**Examples**

**View plugin information**

```shell
vfox info nodejs
```

**View specific version path**

```shell
vfox info nodejs@20.0.0
```

**Format output with template**

```shell
vfox info --format "{{.Homepage}}" nodejs
vfox info --format "{{.InstallPath}}" nodejs
vfox info --format "{{.Path}}" nodejs@20.0.0
vfox info --format "{{.Home}}" nodejs@20.0.0
```

**Machine-readable output** <Badge type="tip" text=">= 1.1.0" vertical="middle" />

```shell
vfox info --json java@17.0.9
```

## Remove

Remove the installed plugin.

**Usage**

```shell
vfox remove [options] <plugin-name>
```

**Options**

- `-y, --yes`: Skip the confirmation prompt.

::: danger
`vfox` will remove all versions of the runtime installed by the current plugin.
:::

## Update

Update a specified or all plugin(s)

**Usage**

```shell
vfox update <plugin-name>
vfox update --all # update all installed plugins
vfox update --check <plugin-name> # show whether there is a newer release
vfox update --check --all # check all installed plugins
```

A plugin whose directory is a link is not updated: `vfox update --all` skips it and `vfox update <plugin-name>` leaves the link in place and exits with an error. <Badge type="tip" text=">= 1.1.2" vertical="middle" />

**Options**

- `-a, --all`: Update all installed plugins.
- `--check` <Badge type="tip" text=">= 1.1.2" vertical="middle" />: Show the added version and the newer one, if there is one, without downloading or changing any plugin.

```shell
$ vfox update --check --all
alpha     0.1.0    cannot check: no manifest (updateUrl)
dev       0.1.0    skipped: its directory is a link
golang    0.3.0    -> 0.4.0
nodejs    0.5.0    latest
```

A plugin that does not load is listed with the version `unknown`. If a lookup fails, the other plugins are still checked and the exit status is 1. Otherwise it is 0, whether or not there is a newer release.
