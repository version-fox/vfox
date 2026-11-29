# vfox project guidance

vfox is a cross-platform SDK version manager with Lua plugins and Global, Project, and Session scopes. Use the Go version declared in [go.mod](go.mod).

This is the single project-wide guide. Keep behavior descriptions aligned with the implementation; use file paths and symbol names instead of fixed command counts, test counts, or source line numbers.

## Build and verification

Choose verification for the affected behavior. Run from the repository root:

```bash
# Build
go build .

# Focused tests; choose the affected package
go test ./internal/sdk -v

# Full suite for changes that affect multiple packages
go test ./...

# Coverage when needed
go test ./... -coverprofile=coverage.out -covermode=atomic
```

- For behavior changes, add or update tests that exercise the relevant behavior. Reproduce bugs with a failing regression test before fixing them when practical.
- Documentation and formatting changes do not require new tests. Check their diff and any affected examples or references.
- Do not remove or weaken assertions merely to make a failure pass. Update or remove obsolete tests when an intentional behavior change justifies it.
- Format changed Go files with `gofmt -w <files>`. Use `go fmt ./...` when formatting the whole module is intended; preserve unrelated working-tree changes.
- Format changed Lua files with `stylua <files>` (settings in [stylua.toml](stylua.toml)) shell scripts with `shfmt -w <files>` (settings in [.editorconfig](.editorconfig)) and the Fish completion with `fish_indent -w completions/vfox.fish`. The `format` job in [ci.yml](.github/workflows/ci.yml) fails on `gofmt -l .`, `stylua --check .`, `shfmt -d install.sh scripts/*.sh completions/bash_autocomplete` and `fish_indent --check completions/vfox.fish`, with the StyLua, shfmt and Fish versions that it pins.
- The `lint` job in [ci.yml](.github/workflows/ci.yml) runs `golangci-lint run ./...` with [.golangci.yml](.golangci.yml) (the default linters) for `GOOS` linux, darwin and windows, then `actionlint` (which runs ShellCheck on workflow `run` steps), `shellcheck install.sh scripts/*.sh completions/bash_autocomplete`, PSScriptAnalyzer on every `.ps1` file with [PSScriptAnalyzerSettings.psd1](PSScriptAnalyzerSettings.psd1), and `lua-language-server --check . --checklevel=Warning` with [.luarc.json](.luarc.json), with the releases it pins. Suppress a finding at its function or script with a reason, as the existing `SuppressMessageAttribute` uses do, rather than adding a repo-wide exclusion. Check `Close` on files you write and check `os.Rename`; for read-only files and best-effort cleanup write `_ = f.Close()` or `_ = os.Remove(path)` and say why when it isn't obvious. errcheck skips `_test.go` files and `Close` on `io.ReadCloser` values.
- Use `go mod tidy` for dependency maintenance and `go get <module>@<version>` for intentional dependency changes. These commands can modify `go.mod` and `go.sum`.
- Consult [.github/workflows/ci.yml](.github/workflows/ci.yml) for CI checks and `go.mod` for the required Go version.
- The CLI tests in `cmd/commands` (`cliFixture` in [cli_test.go](cmd/commands/cli_test.go)) run on Windows too, where selecting an SDK globally writes the user's PATH to the registry. `newCLIFixture` therefore skips there unless `VFOX_TEST_WINDOWS_REGISTRY=1`, which only a runner or VM that is thrown away should set (the `build` job in ci.yml does). Write new CLI tests so that they work on Windows: create commands with `writeCommand` and name them with `commandFile` (Windows runs files with a `PATHEXT` extension only), build PATH values with `pathList`, compare what `vfox env` and `vfox activate` export for bash with `shellPath`/`shellPaths` (`/c/a/b` on Windows), and make links with `linkDirectory` and `linkFile` (a junction and a hard link there, which need no privilege). The separate fixture in [env_test.go](cmd/commands/env_test.go) still skips on Windows.
- Tests that start a real shell skip when it is not installed: Fish (`TestFishCompletion`) and Nushell (`TestNushellSessionUsesTheBaselineItRecorded`, which builds vfox and runs `nu` on the `vfox.nu` it generates). The `fish-completion` and `nushell` jobs in ci.yml install them; the Nushell job pins a release by its SHA-256 and sets `VFOX_TEST_NUSHELL=1`, which turns a missing `nu` into a failure.

## E2E and release workflows

- [scripts/e2e-test.sh](scripts/e2e-test.sh) and [scripts/e2e-test.ps1](scripts/e2e-test.ps1) install SDKs, change vfox state, and clean installation or user directories. Run them only in a disposable environment such as a CI runner or VM. Setting `VFOX_HOME` alone does not isolate the Unix script from the real user's vfox directory; Windows global use also writes user environment settings to the registry.
- [scripts/e2e-msix-test.ps1](scripts/e2e-msix-test.ps1) also requires a disposable Windows runner or VM. It creates a temporary trusted certificate, installs and upgrades MSIX bundles, and verifies global SDK selections through the host registry. It restores the fixture's registry values and removes its packages and certificate on exit.
- `./scripts/bump.sh <version>` changes the runtime version, stages it, commits, and creates a local tag. Use it for requested versioning work with the staging state reviewed; it does not push.
- `goreleaser release` runs the release workflow, including a GitHub draft release and configured distribution updates. Use it for requested release work. See [.goreleaser.yaml](.goreleaser.yaml) and [.github/workflows/go-releaser.yml](.github/workflows/go-releaser.yml).

## Responsibilities and imports

- Commands obtain SDKs through `Manager.LookupSdk` or `LookupSdkWithInstall`, then call SDK methods such as `Install`, `UseWithConfig`, and `Uninstall`.
- `Manager` lives in the `internal` package. It owns SDK lookup and lifetime, plugin discovery/add/update/remove, and orchestration. Plugin loading and validation belong to that management work.
- The SDK layer implements runtime installation, version resolution, scope links, and lifecycle hook calls. Keep these implementations out of Manager and commands.
- The plugin layer loads Lua code and implements hook invocation. Commands and Manager delegate SDK lifecycle hooks through SDK methods.
- Check `NewSdkManager` errors before deferring `manager.Close()`. Manager owns cached SDK lifetimes, SDK owns its plugin, and callers creating temporary plugins own their cleanup.

Allowed project-internal dependencies are listed below. `shared` includes the `internal/shared` package and its subpackages.

| Package or subtree | Allowed internal dependencies |
|---|---|
| `cmd/` | `internal` Manager, `sdk`, `shell`, `env`, `pathmeta`, `config`, `shared` |
| `internal` Manager | `sdk`, `plugin`, `env`, `pathmeta`, `config`, `shared` |
| `internal/sdk` | `plugin`, `shell`, `env`, `pathmeta`, `shared` |
| `internal/plugin/` | Packages within `plugin/`, `env`, `config`, `shared` |
| `internal/shell` | `env`, `shared` |
| `internal/env` | `pathmeta`, `config`, `shared` |
| `internal/pathmeta`, `internal/config` | `shared` |
| `internal/shared/` | Other packages within `shared/` |

Keep imports acyclic. Shared utilities must not depend on SDK, plugin, environment, configuration, or orchestration packages. Resolve dependency questions within the task's scope; keep unrelated refactoring separate.

## Code conventions

- Use the existing Apache 2.0 header style for new Go source files, without requiring a fixed line count. Preserve valid build-constraint placement.
- Group imports as standard library, third-party packages, then project packages in code being changed.
- Return errors from library code; do not introduce `log.Fatal` there. Preserve error chains with `fmt.Errorf("context: %w", err)`.
- Handle errors or explain intentional best-effort behavior, such as optional clipboard operations or cleanup.
- Keep `unsafe` limited to necessary platform API interop, such as Windows elevation and environment-change broadcasts.
- Line endings are set by [.gitattributes](.gitattributes): `* text=auto` keeps committed text as LF and lets `core.autocrlf` choose each machine's checkout style, while shell and PowerShell scripts, `completions/**`, Go toolchain files, Lua sources, and checksum manifests are pinned to `eol=lf`. Pin any new file that a shell or tool parses byte-for-byte, and keep `text=auto` (never a blanket `* text`) so binaries stay untouched. After changing the rules, verify with `git add --renormalize .` (no staged content diff) and fresh clones with `core.autocrlf=true` and `false`.

## CLI behavior

- Register command definitions in [cmd/cmd.go](cmd/cmd.go). Helpers and platform-specific files may share a command implementation.
- Use `CategorySDK` or `CategoryPlugin` for commands belonging to those groups. Utility commands may be uncategorized.
- Keep `activate` hidden unless CLI visibility changes are part of the task. Users still invoke `vfox activate <shell>` during shell setup.
- Activation and environment output is evaluated by the shell; keep unrelated output out of generated shell code. Diagnostics belong to `use` and `doctor`, never to `activate` or `env`; `env` runs at every prompt, so it gets no new checks.
- SDK argument parsing is command-specific. Check the relevant parser before changing version prefixes, `@latest`, or `exec` arguments and its `--` separator.
- `link` registers an SDK that already exists (`<sdk>@<version> <path>`, or `--detect` through the plugin's `Detect` hook); the version name is used as written. A link's name may be a version number, as the docs give `17.0.9`: `--detect` names what it finds by version, and prefix matching finds those (`use java@21` reaches `21.0.3-tem`). It may not be an alias of the SDK: `Manager.CheckNotAlias` refuses it for `link`, and `detectCandidates` skips it. `doctor` prints findings or `--json` and exits with status 1 only for error findings that are not ignored, by `diagnostics.ignore` or, for one run, by `--ignore` (the same syntax); `doctor --adopt` writes missing receipts. `alias` edits only the `aliases` key of the user config through `config.AliasFile`, which is built on `config.File` (the YAML-document editor that `vfox config` uses for any key): never save a whole `Config` for that, which would write every default as a section the user declared, and keep sections the file does not declare undeclared so they follow the shared config. `install --reinstall` needs the exact installed version and refuses linked ones. `install --as <name>` (`Sdk.InstallAs`) keeps a second copy of a version under a name: the copy lives in `v-<name>/<sdk>-<name>`, so lookups by name need no special case, PreInstall still gets the requested version, and the receipt's `resolved` records the version it resolved to. The name must pass `sdk.ValidCopyName` (a valid version name that is not only digits and dots), must not be an alias of the SDK (`Manager.CheckNotAlias`), must not be installed or linked (an interrupted installation under it does not count), and cannot be the version the request resolves to. A copy is never matched by prefix: `preUse`, and the installed versions given to plugins in `PreUse` and `ParseLegacyFile`, leave copies out (`matchableInstalledItems`, `matchableVersions`), and `uninstall` moves the global version to an installation before a copy (`fallbackVersions`). Reinstalling a copy reinstalls it from its receipt's `requested` version under the same name, and refuses unless that still resolves to its `resolved` version. `PreInstall` gets the installed versions (`installedSdks`, as in `PreUse`, copies left out) only for a plain install, so a plugin can map a version to an installation under another name; `--reinstall` and `--as` get an empty table and resolve the version as typed, a copy's name returned on a plain install is refused, and a version directory that cannot be entered is given to the plugin (unless it is a copy) and refused if the request resolves to it. A copy is marked by `.v-<name>.copy` beside its directory (`copyMarkerPath`), written when the name is claimed and removed by `uninstall`, so `isCopy` knows it without entering the directory; a plain install under that name drops a stale mark.
- `uninstall` of the global version skips a version that cannot take over, for example because its `PreUse` or `EnvKeys` hook fails, with a warning that gives the reason, and changes nothing when none can. It removes the directory of the SDK only when no version directory is left in it, broken ones included (`Sdk.HasVersionDirs`).
- Aliases are resolved for command-line input only (`use`, `uninstall`, `info`, `exec`, `doctor`), through `Manager.ResolveAlias`: an installed version of the same name wins. Never resolve them in version files or in `env`/`activate`.
- Commands that parse `<sdk>@<version>` (`use`, `exec`, `doctor`, `uninstall`, `info`, `install`) keep the version as typed and let `Manager.ResolveVersionName` (`sdk.StripVersionPrefix` for `install`) decide about a leading `v`: a version or alias called as typed wins, and only otherwise is the `v` conventional (`v20.1.0`). Linked versions and aliases may start with `v`, so never trim it while parsing.

## SDK and plugin behavior

- Installation calls `PreInstall`, prepares the main runtime and additions, then calls optional `PostInstall`. Preserve cleanup of partial directories created by a failed attempt. Uninstallation and its optional `PreUninstall` hook belong to SDK.
- Installation keeps the final payload path stable for plugin-generated paths. `Install` uses a sibling `.installing` marker until `PostInstall` completes and a sibling `.lock` file for cross-process exclusion: a second installation of the same version is refused at once. `PreInstall` runs without a lock, so plugin code never runs under one: a slow `PreInstall` holds up nothing, and a `PreInstall` or `PostInstall` can install another version. `.install.lock` in the SDK's installation root is taken after `PreInstall`, only to decide on the resolved name and claim it (its `.installing` marker written), and released before the download and `PostInstall`. Under it the list is built again (`preInstallList`); if it no longer names the same versions, or the same versions being installed (a reinstall keeps its key), another installation installed or claimed one meanwhile, so the lock is released and `PreInstall` is asked again with the new list. The list includes versions another installation is running (`installingVersions`: marker present and lock held); a plain install mapped to one of those releases the SDK lock, waits on that version's `.lock` (`waitForInstallation`, `installLockWait`) and asks again. With the version's `.lock` taken, a plain install mapped onto a version that was in its list but is no longer installed (`Uninstall` takes no lock) asks `PreInstall` again rather than installing an answer that may only name that version. `PostInstall` runs with its version's `.lock` path added to `__VFOX_POST_INSTALL_LOCKS`, a JSON array of base64-encoded byte strings because a path can contain the path list separator or bytes that are not valid UTF-8 (restored afterwards), and `waitForInstallation` fails at once for a lock listed there: the install was started by that `PostInstall`, in a child process or in-process, and would wait for itself. What an interrupted `install --as` left (its `.installing` marker present) is not a copy for `isCopy`, so a plain install of that name works as on main; while `install --as` is still running (`copyBeingMade`), a plain install resolved to the name is refused as for a copy. A reinstall of a copy whose receipt cannot be read is refused with the reason and the directory, not reinstalled as a plain version. Waits print that they wait, and only a lock that is held is reported as another installation; other lock errors are returned as they are. Preserve interrupted-install retry and legacy marker-free payloads; do not unlink the lock file after releasing it. Lock files are shared by everyone who installs into the same VFOX_HOME: `openInstallLock` creates them with mode 0666 less the umask, and opens one it cannot write for reading, which flock and LockFileEx accept; nothing is ever written to them.
- `Install` writes the receipt (`.vfox-receipt.json` in the version directory) after `PostInstall` and before it removes the marker. A receipt is advisory: failing to write it never fails an install, and a version without one is a legacy install for which every check that needs a baseline stays silent. Receipts never store request headers, and source URLs lose credentials and query. `Reinstall` is the same flow without the "already installed" short-circuits; it must resolve to the version it was given.
- A linked version is a link at `v-<version>/<name>-<version>` plus a receipt with `origin: linked`. `CheckRuntimeExist` and `GetRuntimePackage` follow links (`os.Stat`, not `DirEntry.IsDir()`, so Windows junctions work too). `Uninstall` removes only the link and the version directory for a linked version, never recurses into the target, and does not run `PreUninstall`; it must also work when the target is gone. A link made by hand without a receipt counts as linked.
- `Sdk.Diagnose` only reads. `Use` runs its fast checks for the selected version and prints warnings (`diagnostics.onUse`, `diagnostics.ignore`); `Manager.Diagnose` adds the checks that are not about one SDK for `doctor`. Finding IDs are stable API (`diagnostics.ignore`, `doctor --json`). The shadow check uses the PATH order `env` is going to export, via `RuntimeEnvContext.FindShadows`; plugins do not scan PATH. The first match for a command ends its search; when that match is the same file as the SDK's own command (`os.SameFile`, so links to it count) it is not a shadow.
- Version resolution calls optional `PreUse` first. If no version is returned, use the existing exact-installed and prefix-matching logic. `IsNoResultProvided(err)` permits fallback; actual hook errors propagate. `UseWithConfig` checks that the resolved version is installed before applying scope state.
- `Current` checks the highest-priority configured version. Activation/export uses the separate installed-version fallback in [tool_resolution.go](cmd/commands/tool_resolution.go), and so does `doctor` to pick the version whose PATH it checks (`Manager.Diagnose` takes that choice from the command layer, which may reach the fallback; `internal` may not). `loadToolChain` there reads the version files, legacy ones included, for `env`, `activate`, `doctor` and `current`; preserve the caller-specific behavior (`current` treats version files it cannot read as configuring nothing, as `Sdk.Current` does, and skips a version that is blank after trimming for the next scope down, where `Sdk.Current` stops at the highest-priority configured version).
- `EnvKeysForScope` passes scope link paths to the plugin and does not create links. Use the platform helpers in `env` to create/remove directory links for the main runtime and additions, preserving links that already point to the correct target.
- `Available(args)` caches only calls without arguments, in the plugin's `.available.cache`. A call with arguments, such as `vfox search <sdk> --no-cache`, reads and writes no cache and calls the hook every time. Preserve `AvailableHookDuration` semantics: `0` disables caching and `-1` means no expiry.
- Required Lua hooks are `Available`, `PreInstall`, and `EnvKeys`; optional hooks are `PostInstall`, `PreUse`, `ParseLegacyFile`, `PreUninstall`, `Fingerprint`, and `Detect`. `Fingerprint` returns `{facts = {...}}`, must only read and be fast, and is called after install/link and again by `Diagnose`; `Detect` returns the SDKs found on the machine for `link --detect`. Plugin metadata may declare `shadowHints`. Hooks receive context tables, such as `PLUGIN:PreInstall(ctx)` using `ctx.version`. Use [model.go](internal/plugin/model.go) for fields/results and the codec for structured conversion.
- Plugin loading prefers `main.lua`, with local modules in the plugin directory. Otherwise it loads `metadata.lua` and hook files, and `require` searches the `hooks` directory before the `lib` directory (module `a.b` is `a/b.lua`). `package.path` holds the templates for these directories, but `LuaVM.LimitPackagePath` searches the directories themselves, so they still work under a HOME that contains `;` or `?` (a template a plugin builds from its own path does not). On every `require`, templates a plugin puts before or after vfox's in `package.path` are searched in Lua's order. Preserve package-path restrictions and plugin-local module support.
- Preserve runtime-global initialization after plugin scripts load. Consult [module registration](internal/plugin/luai/module/module.go) for available built-ins, and both `HookFuncMap` and invocation code for hook names, case, and filenames.

## Configuration and environment behavior

Tool selections support simple versions and attributes:

```toml
[tools]
nodejs = "21.5.1"
java = { version = "21", vendor = "openjdk" }
```

- Within a directory, [pathmeta.LoadConfig](internal/pathmeta/config_loader.go) tries `.vfox.toml`, then `vfox.toml`, then `.tool-versions`. Reading `.tool-versions` attempts to write a migrated `.vfox.toml` while retaining the original.
- Other legacy files are handled through enabled plugins and their declared `LegacyFilenames` order. There is no core-wide ordering of `.nvmrc`, `.node-version`, and `.sdkmanrc`. Activation/export uses legacy results only for tools absent from the loaded project configuration.
- vfox settings live in `config.yaml`; their shared/user merge behavior is implemented by [LoadConfigWithFallback and Merge](internal/config/config.go). New sections must be pointer structs so `vfox config` can list and set them. `diagnostics`, `path` and `aliases` are such sections; a section only replaces the shared one when the user's file declares it, and aliases of both files are combined. A config file vfox creates must not declare them, or the first run would pin their defaults over the shared values: list new sections of this kind in `setOnDemand` in [config.go](internal/config/config.go). `vfox config <key> <value>` and `--unset` change the user's file, never the merged config, through `config.File` (`Set` and `Unset`, which check the key and the value against `Config`): `Set` writes only that key, keeping the other keys and the comments, and `Unset` removes the key and the sections it leaves empty, because a section the file declares replaces the shared one as a whole. `File.Save` refuses to write a file that does not load as a `Config`. A section that a file may declare with the one key that was set must keep its other defaults when they are not zero values (`UnmarshalYAML`, as `Path`, `Diagnostics` and `LegacyVersionFile` do). `Config.SaveConfig` writes every section and is not how the user's file is changed.
- Config chains append from lowest to highest priority. Use `GetToolConfig`/`GetToolVersion` for the winning configuration, or `GetToolConfigsByPriority` for fallback candidates; check the found flag before using a returned scope.
- Within vfox-managed paths, priority is Project > Session > Global. Append paths in that order; merge ordinary variables in reverse order so Project wins.
- Final PATH assembly preserves user paths before the first existing vfox path, such as an activated virtualenv: preserved prefix > vfox-managed paths > remaining system paths. Which of those entries stay in front depends on `path.mode` (`baseline`, the default, keeps those added after `vfox activate`; `legacy` keeps all, as vfox 1.0.x did; `aggressive` keeps only active virtualenv/conda directories and `path.preserve`); see [pathpolicy.go](internal/env/pathpolicy.go), [SplitSystemPaths](internal/env/context.go) and [environment export](cmd/commands/env.go). `vfox exec` puts the SDK paths before the preserved prefix.
- `vfox activate` records the PATH it found, minus vfox directories, in `__VFOX_ORIG_PATH` once per shell session (recomputed for an inherited session, never exported while resolving an IDE environment). `vfox env` only reads it. Nushell cannot evaluate what `activate` prints, so the `vfox.nu` template in [nushell.go](internal/shell/nushell.go) records it itself in `export-env`, before the first `env` call (the PATH as it is then, vfox directories included, which `env` skips anyway); a real Nushell checks that in `TestNushellSessionUsesTheBaselineItRecorded`, because the text of the script cannot show it. A missing baseline means legacy behavior. The cached `env` output is also keyed by the PATH policy (`RuntimeEnvContext.PathPolicyKey`: `path.mode`, the expanded `path.preserve`, the active virtualenv/conda directories), because `config.yaml` is not among the files whose modification time is tracked; a setting that changes the PATH order has to be part of that key. It is keyed by the project scope as well (`projectToolsKey` in [env.go](cmd/commands/env.go): the project SDK directory and the project tools, empty when there are none), because legacy version files such as `.nvmrc` are not tracked either. It is also keyed by what is installed (`installsStamp`: whether the plugin of each configured tool is added and the modification time of its install directory) and by the links the output points at (`linksStamp`: which of `<link dir>/<name>` exist in the project, session and global link directories, taken again after the slow path, which makes them), because `vfox install`, `vfox add` and a removed `.vfox` change neither a tracked file nor the PATH. Config file times are compared with `!=` in nanoseconds, so a file replaced by an older one counts as changed.
- `baseline` is the default `path.mode`, defined once as `config.DefaultPathMode` in [path.go](internal/config/path.go): `EmptyPath`, both fallbacks of `EffectiveMode` (an empty or unknown value is the default, never a failure of a command that runs at every prompt) and the starting mode of `pathPolicy()` use it. `EffectiveMode` must name `legacy` as a case of its own, since it is no longer the fallback. Only `baseline` uses the recorded baseline to decide what stays in front; without one it behaves like `legacy`, so an upgrade does not reorder the PATH of a running shell. `aggressive` demotes the same entries with or without a baseline. In tests, a setting that has to survive a merge or a save needs a value other than the default (`legacy`), or the assertion cannot fail.
- Preserve state-cache invalidation on configuration, project, and PATH changes. Use named scope constants; their numeric values do not define priority.

## Paths and platforms

- The user root uses an existing `~/.version-fox` directory, otherwise `~/.vfox`. It holds user configuration, temporary session state, and global SDK links.
- The shared root is `VFOX_HOME`, defaulting to the user root. Its default directories are `plugin/` and `cache/`, with shared settings in `config.yaml`.
- `storage.sdkPath` overrides the SDK installation root only. Preserve the legacy installation lookup in `sdk.NewSdk` when changing storage behavior.
- Global links use `<user-root>/sdks`; project links use `<project>/.vfox/sdks`, except when that is the global link directory (the project is the home directory), where they go to the session directory; session links use `PathMeta.Working.SessionSdkDir`. Use [PathMeta](internal/pathmeta/path_meta.go) and [RuntimeEnvContext](internal/env/context.go) to resolve them.
- SDK directory links use Unix symlinks and Windows junctions. The separate `shared/shim` utility is not the SDK directory-link implementation.
- Supported release OS/architecture combinations are defined in [.goreleaser.yaml](.goreleaser.yaml). Shell implementations live in [internal/shell/](internal/shell/).
- Shell integration variables are defined in [env/flag.go](internal/env/flag.go) and [pathmeta/path_meta.go](internal/pathmeta/path_meta.go); preserve their contracts when changing hooks.

## Shared utilities

- Keep filesystem, network, clipboard, and process effects explicit in utility contracts; keep SDK lifecycle and scope policy in their owning packages.
- A download checks the response status with `util.UnexpectedStatusError` ([status.go](internal/shared/util/status.go)) before the file is created.
- A URL that goes into an error, a message or a `--debug` line goes through `util.RedactSourceURL`; the error of a request or of `url.Parse` goes through `util.RedactError`.
- Review synchronization when changing shared state. A mutex in one cache instance does not establish safety between instances or processes using the same file. Logger level changes are not synchronized.
- `internal/shared/checksum.go` belongs to the existing `shared` package. File moves and package redesign require a task that calls for that refactoring.

## Where to look

| Area | Entry points |
|---|---|
| CLI registration and commands | [cmd/cmd.go](cmd/cmd.go), [commands/](cmd/commands/) |
| SDK lifecycle and runtime types | [sdk.go](internal/sdk/sdk.go), [runtime.go](internal/sdk/runtime.go) |
| Receipts, linked SDKs, diagnostics | [receipt.go](internal/sdk/receipt.go), [installation.go](internal/sdk/installation.go), [link.go](internal/sdk/link.go), [check.go](internal/sdk/check.go), [finding.go](internal/sdk/finding.go), [manager_doctor.go](internal/manager_doctor.go), [manager_alias.go](internal/manager_alias.go) |
| Plugin loading and hooks | [plugin.go](internal/plugin/plugin.go), [lua_plugin.go](internal/plugin/lua_plugin.go), [model.go](internal/plugin/model.go) |
| Manager and registry | [manager.go](internal/manager.go), [manager_registry.go](internal/manager_registry.go) |
| Paths and tool configuration | [pathmeta/](internal/pathmeta/) |
| Environment and scope handling | [context.go](internal/env/context.go), [pathpolicy.go](internal/env/pathpolicy.go), [shadow.go](internal/env/shadow.go), [env.go](internal/env/env.go), [vfox_toml_chain.go](internal/env/vfox_toml_chain.go) |
| Shell initialization and exports | [shell/](internal/shell/) |
| vfox settings | [config/](internal/config/) |
| Shared utilities | [shared/](internal/shared/) |
| Windows MSIX packaging | [packaging/msix/](packaging/msix/) (`AppxManifest.xml`, `make-msix.ps1`, `gen-assets.ps1`; docs at [msix.md](docs/guides/msix.md); release via [compile-msix.yml](.github/workflows/compile-msix.yml), e2e via [e2e-msix-test.ps1](scripts/e2e-msix-test.ps1)) |
