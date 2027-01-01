# Configuration

`vfox` allows you to change some configurations, all configuration is stored in the `$HOME/.vfox/config.yaml`
file.

::: tip
If you use `vfox` for the first time, a `config.yaml` file will be created automatically. It holds the defaults of the
`plugin`, `registry` and `storage` sections only, so that the other sections keep following the defaults and the
[shared configuration](./multi-user-sharing.md).
:::

## Legacy Version File <Badge type="tip" text=">= 0.4.0" vertical="middle" />

Plugins **with support** can read the versions files used by other version managers,
for example, `.nvmrc` in the case of Nodejs's `nvm`.

This capability is **turned on by default**. The related configuration options are as follows:

```yaml
legacyVersionFile:
  enable: true
  strategy: "specified" # Parsing strategy
```

- `enable`: Whether to enable legacy version file parsing functionality
- `strategy`: Parsing strategy, see strategy options below for details

### Strategy Options

`vfox` supports the following three parsing strategies:

- `latest_installed`: Use the latest installed version
- `latest_available`: Use the latest available version
- `specified`: Use the version specified in the legacy file (default)

::: warning

1. If both `.vfox.toml` and other version manager's configuration files (`.nvmrc`, `.sdkmanrc`, etc.) exist in the
   directory, `vfox` **priority read** the `.vfox.toml` file.
2. Enabling this feature may cause `vfox` to refresh environment variables slightly slower, **please enable it according
   to your needs**.

:::

If you want to disable this feature, you can use the command: `vfox config legacyVersionFile.enable false`

### `.tool-versions`

`vfox` reads `.tool-versions` itself, not through a plugin, and the options above do not apply to it.

The first time `vfox` reads a directory that has a `.tool-versions` but no `.vfox.toml` or `vfox.toml`, it writes the
same tools and versions into a new `.vfox.toml` next to it. Commands that only show something, such as `vfox current`,
do this too. `.tool-versions` stays as it is.

Only lines with exactly one version are copied. A line with several, such as `nodejs 22.0.0 20.0.0`, is skipped.

::: warning
From then on `vfox` no longer reads `.tool-versions` in that directory. A later change to it, by you, a teammate, asdf
or mise, has no effect until you make the same change in `.vfox.toml`, or delete `.vfox.toml` so that `vfox` copies the
file again.
:::

The new `.vfox.toml` is an ordinary project file: commit it, or add it to `.gitignore`. If it is not committed, every
checkout keeps the versions that `.tool-versions` had when `vfox` first read it there.

## Proxy Settings

::: tip
Currently only support http(s) proxy protocol
:::

**Format**: `http[s]://[username:password@]host:port`

```yaml
proxy:
  enable: false
  url: http://localhost:7890
```

## Storage Settings

By default, `vfox` stores SDK cache files in the `$HOME/.vfox/cache` directory.

::: danger !!!
Before configuring, please make sure that `vfox` has write permission to the folder.⚠⚠⚠
:::

```yaml
storage:
  sdkPath: /tmp
```

`storage.sdkPath` is the root directory used to store SDKs. For example, if `sdkPath` is `/tmp`, Node.js will be installed under `/tmp/nodejs/`.

`storage.sdkPath` must be an absolute path, both when set with `vfox config storage.sdkPath` and when read from `config.yaml`. A relative value is rejected with `storage.sdkPath must be an absolute path`, and a leading `~` is not expanded; write the home directory out in full. An empty value leaves the default install root in use. If your own `config.yaml` already has a relative value, repair it with `vfox config --unset storage.sdkPath` or `vfox config storage.sdkPath /absolute/path`; those edits still work even while the configuration fails to load. A relative value in a shared configuration must be fixed in that file.

`vfox migrate <path>` moves the current install root and sets `storage.sdkPath`. `vfox config storage.sdkPath` only changes the setting.

::: warning Compatibility Note
`v1.0.2` to `v1.0.7` incorrectly treated `storage.sdkPath` as a shared root and installed SDKs under `sdkPath/cache/<sdk>`.

This behavior has been corrected to match `v0.10.x`. Existing SDKs under the incorrect `cache` path are still temporarily supported. New installs use the correct layout `sdkPath/<sdk>`.

If both `sdkPath/<sdk>` and `sdkPath/cache/<sdk>` exist, `vfox` will prefer `sdkPath/<sdk>`.
:::

## Plugin Registry Address

`vfox` will default to retrieve plugins from [plugins registry](https://version-fox.github.io/vfox-plugins).

If you want to use **your own registry or third-party mirror registry**, please configure it following:

```yaml
registry:
  address: "https://version-fox.github.io/vfox-plugins"
```

::: tip Available Mirrors

- <https://cdn.jsdelivr.net/gh/version-fox/vfox-plugins/plugins>
- <https://rawcdn.githack.com/version-fox/vfox-plugins/main/plugins>
  :::

Set the registry for plugin manifests and the GitHub mirror for upgrades, GitHub archives listed in those manifests <Badge type="tip" text=">= 1.1.1" vertical="middle" />, and SDK archives that plugins download from GitHub <Badge type="tip" text=">= 1.1.2" vertical="middle" />.

```sh
vfox config registry.address https://rawcdn.githack.com/version-fox/vfox-plugins/main/plugins
vfox config github.baseUrl https://gh-proxy.org/https://github.com
```

Only `https://github.com` and `http://github.com`, and path-proxy bases ending in `/https://github.com` or `/http://github.com`, get the release API rewritten to `api.github.com`; a host-only mirror (such as `https://kkgithub.com`) is used as-is for the release API, so it must serve the GitHub API under its own host.

Plugins can read the same two bases from `RUNTIME.githubBaseUrl` and `RUNTIME.githubApiBaseUrl` (`https://github.com` and `https://api.github.com` when `github.baseUrl` is unset), so a plugin that builds its own GitHub requests can follow the mirror. vfox does not rewrite the URLs of a plugin's own requests. <Badge type="tip" text=">= 1.1.2" vertical="middle" />

If the environment variable `GITHUB_TOKEN` is set, vfox sends it with the requests that plugins make to `https://api.github.com` through the [HTTP library](../plugins/library/http.md), and never to a mirror. A plugin that uses `RUNTIME.githubApiBaseUrl` therefore gets no token while `github.baseUrl` names a mirror. <Badge type="tip" text=">= 1.1.2" vertical="middle" />

When `PreInstall` returns a `url` that begins with `https://github.com/`, for the SDK itself or for an addition, `vfox install` downloads it from the mirror. Any other URL is used as it is. The checksums that the plugin returns still have to match, `Authorization`, `Proxy-Authorization` and `Cookie` headers from the plugin are not sent to the mirror, and the install receipt keeps the original URL. If the mirror does not have an archive, the error names the URL that was requested; unset `github.baseUrl` to download from GitHub again. <Badge type="tip" text=">= 1.1.2" vertical="middle" />

If sudo uses root’s home, set root’s mirror with `sudo vfox config github.baseUrl https://gh-proxy.org/https://github.com`.

::: warning
`github.baseUrl` decides where `vfox upgrade` downloads the new binary from, and where plugins and their SDK archives on GitHub come from. The zip of a plugin is checked against the `sha256` in the registry's manifest, when the manifest has one. `vfox upgrade` compares the SHA-256 of the archive with the `checksums.txt` of the same release and stops if they differ, if the mirror does not serve `checksums.txt`, or if that file has no line for the archive. That file comes from the same mirror, and its signature is verified only when [cosign](https://docs.sigstore.dev/cosign/system_config/installation/) is installed (see [Upgrade](../usage/core-commands.md#upgrade)). Both `http://` and `https://` are accepted, so only set it to a mirror you trust. vfox never sends `GITHUB_TOKEN` to the mirror, but a plugin can read the variable and send it anywhere, so the same goes for the plugins you add. An SDK archive is not verified when its plugin returns no checksum. A value in a shared `config.yaml` applies to every user of that `VFOX_HOME`.
:::

## Cache Settings

`vfox` caches non-empty results of the `search` command (`Available` hook) by default to reduce network requests. The
default cache time is `12h`. Empty results and searches with plugin arguments are not cached. Neither are searches of a plugin whose directory is a link, made by `vfox add --link` or by hand. <Badge type="tip" text=">= 1.1.2" vertical="middle" />

::: warning Special Value

- `-1`: Never expire
- `0`: Do not cache

Any other value needs a unit. vfox refuses a config file with a bare number such as `3600`.
:::

```yaml
cache:
  availableHookDuration: 12h # s second, m minute, h hour
```

::: tip Cache File Path
`$HOME/.vfox/plugin/<plugin-name>/.available.cache`

The cache key does not include `RUNTIME.envType`. Do not reuse this file across different libc environments; remove it when moving a plugin directory between glibc and musl hosts.
:::

A search without plugin arguments is reused only for the same relevant environment. That is every variable the plugin reads with `os.getenv`, including a read while the plugin file is loading and a read through a saved reference such as `local getenv = os.getenv`. It also includes `HTTP_PROXY`, `HTTPS_PROXY`, `NO_PROXY` and the lowercase names, because the built-in HTTP client follows them when vfox has no proxy of its own configured. An unset variable is not treated as an empty one. The cache file keeps only a digest of each value, never the value itself, so a token or proxy password in the environment is not written to disk, and the file is readable by you alone. A shell command or anything else that does not go through `os.getenv` is not part of the key, and neither are `RUNTIME.githubBaseUrl`, `RUNTIME.githubApiBaseUrl` and the `GITHUB_TOKEN` that vfox adds to requests to the GitHub API: after `github.baseUrl` or the token changes, a result cached before is used until it expires or the cache file is deleted. Expired entries are dropped, and only the eight newest environment variants of each argument list are kept. A cache file that cannot be read is replaced on the next successful search; the search itself still returns the hook's list.

## Gitignore Settings <Badge type="tip" text=">= 1.0.12" vertical="middle" />

When you run `vfox use <sdk>@<version> -p` (project scope), `vfox` creates a `.vfox/` directory at the project root and, by default, appends `.vfox/` to the project's existing `.gitignore` (it will not create a new `.gitignore` if one is absent).

If you manage `.vfox/` through a [global gitignore](https://git-scm.com/docs/gitignore) (`core.excludesfile`) and prefer that `vfox` not touch the project's `.gitignore`, you can disable this behavior:

```yaml
gitignore:
  enable: true # set to false to disable auto-updating .gitignore
```

To disable via command:

```shell
vfox config gitignore.enable false
```

## Diagnostics Settings <Badge type="tip" text=">= 1.1.0" vertical="middle" />

After `vfox use`, `vfox` checks the version it just selected and prints what deserves attention, for example that the
`node` you get is not the one you selected because another `node` sits earlier in `PATH`. These are the fast checks of
[`vfox doctor`](../usage/core-commands.md#doctor); they never make `vfox use` fail.
One more check, `scope.shadowed`, is made only after `vfox use`: it says so when a closer scope, such as the
`.vfox.toml` of the project, selects another version. <Badge type="tip" text=">= 1.1.2" vertical="middle" />

```yaml
diagnostics:
  onUse: true # set to false to stop running the checks after `vfox use`
  ignore: # silence findings: <finding-id>[:<sdk>[@<version>]]
    - "sdk.drift:flutter@3.47.0"
    - "path.shadowed:nodejs"
```

To switch the checks off via command:

```shell
vfox config diagnostics.onUse false
```

## PATH Order Settings <Badge type="tip" text=">= 1.1.0" vertical="middle" />

`vfox` puts its own directories at the front of `PATH`, but it can leave other directories in front of them. That is
what you want for a Python virtualenv that you activate after `vfox`, but not for the system directories: macOS
`path_helper` moves them to the front of a login shell, and the Windows machine `PATH` comes before the user `PATH`
that `vfox use -g` writes to. `pnpm setup` also appends a line to your shell startup file that puts `$PNPM_HOME` first.
With such a directory in front, `node` or `java` keeps being the one from the system (or from pnpm) no matter what
`vfox use` says. `vfox doctor` tells you when this happens. `path.mode` decides which of the directories in front of
`vfox`'s stay there.

```yaml
path:
  mode: baseline # legacy | baseline | aggressive
  preserve: [] # directories that always stay in front of vfox's, e.g. ["~/.cargo/bin"]
```

- `legacy`: everything in front of the first `vfox` directory stays in front of it. This is how `vfox` 1.0.x behaved.
- `baseline` (the default): only what was added to `PATH` **after** `vfox activate` ran stays in front. What was already
  in `PATH` when `vfox` was activated, such as the system directories above, goes behind the `vfox` directories.
  `vfox activate` records that `PATH` in `__VFOX_ORIG_PATH`. A directory you rely on being in front of `vfox`'s can be
  listed in `preserve`.
- `aggressive`: only the directories of an active virtualenv or conda environment and the ones in `preserve` stay in front.

The directories of an active virtualenv or conda environment (`VIRTUAL_ENV`, `CONDA_PREFIX`) always stay in front.

::: info 📌 Coming from vfox 1.0.x
`vfox` 1.0.x kept everything in front of its first directory in front of it, which is what `legacy` does. If you rely on
that, run `vfox config path.mode legacy`. If only a few directories have to stay in front, list them in `path.preserve`
instead.
:::

::: tip
A setting change applies at the next prompt of a shell. `baseline` also needs the `PATH` that `vfox activate` recorded
when that shell started; a shell that was started before `vfox` was upgraded has none and behaves like `legacy` until
you open a new terminal.
:::

## Security Settings <Badge type="tip" text=">= 1.1.2" vertical="middle" />

By default, if a plugin returns a download without a checksum, `vfox` warns and installs it anyway. To refuse installs
whose sources are not verified against a checksum, enable `security.requireChecksum`:

```yaml
security:
  requireChecksum: false # set to true to refuse installs that come without a checksum
```

To enable via command:

```shell
vfox config security.requireChecksum true
```

When `security.requireChecksum` is `true`, `vfox install` (including `--reinstall`, `--all`, `--as`, and installs
started by `vfox exec` and `vfox search`) refuses a version before downloading anything if the main package or any
addition with a remote URL or local file path comes without a checksum. Items without a `url` and paths to directories
have no file to verify and are not covered. A refused `--reinstall` leaves the existing installation untouched.

The exception is a file that the plugin takes out of the main package as an addition. `vfox` can only check it once the
main package is unpacked, so without a checksum it is refused after the download. A `--reinstall` puts the existing
installation back then.

A value in a shared `config.yaml` applies to every user of that `VFOX_HOME` unless a user's own `config.yaml` declares
a `security` section. Downloads that a plugin performs itself (for example with `http` in `PreInstall` or in
`PostInstall`) and installers it runs are outside what `vfox` sees and are not covered by this setting.

## Aliases <Badge type="tip" text=">= 1.1.0" vertical="middle" />

Names you give to installed versions with [`vfox alias`](../usage/core-commands.md#alias) are stored in the same file.
They are resolved for what you type on the command line only, never in `.vfox.toml`. `vfox alias` changes the
`aliases` key and nothing else: the rest of your file stays as it is, so a section it does not set keeps following the
shared configuration.

```yaml
aliases:
  java:
    j17: 17.0.9-tem
    j21: 21.0.1-graal
```

## Config Command

Setup, view config

**Usage**

```shell
vfox config [<key>] [<value>]

vfox config proxy.enable true
vfox config proxy.url http://localhost:7890
vfox config storage.sdkPath /tmp
vfox config path.mode legacy
```

`key`: Configuration item, separated by `.`.
`value`: If not passed, look at the value of the configuration item.

`vfox config <key> <value>` changes your own `config.yaml`, and in it only the key you name: the other keys and the
comments of the file stay as they are, and a section you have not set is not added to it, so it keeps following the
defaults and the shared configuration. Lists and tables (`path.preserve`, `diagnostics.ignore`, `aliases`) cannot be set
this way: edit the file, or use [`vfox alias`](../usage/core-commands.md#alias) for aliases.
`legacyVersionFile.strategy` and `path.mode` accept only the values listed on this page; any other value is an error.

Several `vfox` commands can change the same file at the same time, for example in a script that sets keys or selects
SDKs in parallel: each waits for the others and keeps their changes. For that `vfox` leaves a lock file behind,
`config.yaml.lock` and `.vfox.toml.lock` in `$HOME/.vfox`, and `.vfox/.vfox.toml.lock` in a project. A `.vfox` directory
that is created only for the lock has a `.gitignore` of its own, so Git does not show it. A command that has waited 30
seconds fails and names the lock file. On Windows, a command that replaces or removes the global version of an SDK runs
the `EnvKeys` hook of the old version while the others wait, so a plugin whose hook is slow holds them up.

**Options**

- `-l, --list`: list all config.
- `-un, --unset`: remove a config. The key is taken out of your `config.yaml`, and so is a section that this leaves
  empty. A whole section can be removed too (`vfox config --unset path`). A key that the file does not have is not an
  error.

::: tip Shared configuration
Your `config.yaml` is the only file `vfox config` changes. A `path`, `diagnostics`, `proxy`, `gitignore`,
`legacyVersionFile`, `cache` or `security` section that your file declares replaces the section of the
[shared configuration](./multi-user-sharing.md) as a whole: after
`vfox config path.mode baseline`, the `path.preserve` of the shared configuration no longer applies to you.
`vfox config --unset path` removes the section from your file, and the shared one applies again. The same goes for
`vfox config --unset proxy` and the shared proxy.
:::
