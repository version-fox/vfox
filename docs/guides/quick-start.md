# Quick Start

Here we take `Nodejs` as an example to introduce how to use `vfox`.

## 1. Installation

### Windows

<Tabs>
<TabItem label="Scoop">

```shell
scoop install vfox
```

</TabItem>
<TabItem label="winget">

```shell
winget install vfox
```

</TabItem>
<TabItem label="Setup Installer">

Go to the [Releases](https://github.com/version-fox/vfox/releases) page to download the latest version of the `setup` installer, then follow the installation wizard to install.

</TabItem>
<TabItem label="MSIX Bundle">

Go to the [Releases](https://github.com/version-fox/vfox/releases) page to download the latest version of the `.msixbundle` package, then install it with [App Installer](https://learn.microsoft.com/windows/msix/app-installer/installing-apps-pkg) or PowerShell: <Badge type="tip" text=">= 1.0.13" vertical="middle" />

```powershell
Add-AppxPackage -Path .\vfox_<version>_windows.msixbundle
```

The package registers an [app execution alias](https://learn.microsoft.com/windows/apps/desktop/modernize/desktop-to-uwp-extensions) for `vfox.exe`, so the `vfox` command is available on PATH after installation without further configuration. Requires Windows 10 (1809+) or Windows Server 2025+.

::: warning ⚠️ Unsigned Packages
Release `.msixbundle` artifacts are currently unsigned, and Windows blocks installation of unsigned packages. Re-sign the bundle with your own certificate first; see [MSIX Bundle](./msix.md) for the detailed steps.
:::

</TabItem>
</Tabs>

### Unix-like

<Tabs>
<TabItem label="Homebrew">

```shell
brew install vfox
```

</TabItem>
<TabItem label="APT (Debian/Ubuntu)">

```shell
echo "deb [trusted=yes lang=none] https://apt.fury.io/versionfox/ /" | sudo tee /etc/apt/sources.list.d/versionfox.list
sudo apt-get update
sudo apt-get install vfox
```

</TabItem>
<TabItem label="DEB822 (Debian/Ubuntu)">

```shell
sudo tee /etc/apt/sources.list.d/versionfox.sources <<EOF
Types: deb
URIs: https://apt.fury.io/versionfox/
Suites: /
Signed-By: /dev/null
Trusted: yes
EOF
sudo apt-get update
sudo apt-get install vfox
```

If you created `versionfox.sources` earlier without the `Trusted: yes` line, `sudo apt-get update` fails with `does not have a Release file`. Add the line to the existing file:

```shell
echo "Trusted: yes" | sudo tee -a /etc/apt/sources.list.d/versionfox.sources
```

</TabItem>
<TabItem label="YUM (CentOS/Fedora)">

```shell
echo '[vfox]
name=VersionFox Repo
baseurl=https://yum.fury.io/versionfox/
enabled=1
gpgcheck=0' | sudo tee /etc/yum.repos.d/versionfox.repo

sudo yum install vfox
```

</TabItem>
<TabItem label="Install Script">

```shell
curl -sSL https://raw.githubusercontent.com/version-fox/vfox/main/install.sh | bash
```

**User-local Installation (no sudo required)**

If you want to install `vfox` to your user directory (`~/.local/bin`) instead of system-wide, you can use the `--user` flag. This is particularly useful for environments where you don't have sudo access:

```shell
curl -sSL https://raw.githubusercontent.com/version-fox/vfox/main/install.sh | bash -s -- --user
```

This will:

- Install `vfox` to `~/.local/bin` (no sudo required)
- Automatically create the directory if it doesn't exist
- Provide instructions to add `~/.local/bin` to your `PATH`

**Install a Specific Version** <Badge type="tip" text=">= 1.0.11" vertical="middle" />

By default the script installs the latest GitHub release. To install a specific version, use the `--version` flag (with or without the leading `v`):

```shell
curl -sSL https://raw.githubusercontent.com/version-fox/vfox/main/install.sh | bash -s -- --version 0.5.6
```

`--version` can be combined with `--user`, for example:

```shell
curl -sSL https://raw.githubusercontent.com/version-fox/vfox/main/install.sh | bash -s -- --user --version 0.5.6
```

**Install from a Mirror/Proxy** <Badge type="tip" text=">= 1.0.12" vertical="middle" />

If GitHub access is slow or restricted, you can use a proxy/mirror to download both the install script and vfox binaries. Replace `https://gh-proxy.org/` with your available mirror URL:

```shell
curl -sSL https://gh-proxy.org/https://raw.githubusercontent.com/version-fox/vfox/main/install.sh | bash -s -- --vfox-installer-github-base-url="https://gh-proxy.org/https://github.com"
```

Note: the install script itself is also hosted on GitHub, so curl needs to go through the mirror to fetch it; the `--vfox-installer-github-base-url` flag then controls where vfox binaries and API requests are downloaded from. For gh-proxy style mirrors, the parameter value must include the proxied GitHub host (e.g. `https://gh-proxy.org/https://github.com`). The mirror must also serve the `checksums.txt` of the release with a line for the archive, and for v1.0.10 and later also `checksums.txt.sigstore.json`: without it the script stops, even when cosign is not installed. <Badge type="tip" text=">= 1.1.2" vertical="middle" /> The script needs `sha256sum` or `shasum` to check the archive.

Set the registry for plugin manifests and the GitHub mirror for upgrades, GitHub archives listed in those manifests <Badge type="tip" text=">= 1.1.1" vertical="middle" />, and SDK archives that plugins download from GitHub <Badge type="tip" text=">= 1.1.2" vertical="middle" />.

```sh
vfox config registry.address https://rawcdn.githack.com/version-fox/vfox-plugins/main/plugins
vfox config github.baseUrl https://gh-proxy.org/https://github.com
```

If sudo uses root’s home, set root’s mirror with `sudo vfox config github.baseUrl https://gh-proxy.org/https://github.com`.

</TabItem>
</Tabs>

### Check a Download {#check-download}

The install script checks the archive for you. For v1.0.10 and later it also checks the signature of `checksums.txt` when cosign is on `PATH`; v1.0.8 and older are installed after the SHA-256 check alone. To check a `.tar.gz`, `.zip`, `.deb` or `.rpm` file that you downloaded from the [Releases](https://github.com/version-fox/vfox/releases) page, download `checksums.txt` and `checksums.txt.sigstore.json` of the same release into the same directory, and run these commands there. `checksums.txt` does not list the `setup` installer and the `.msixbundle` package.

Compare the file with its line in `checksums.txt`:

```shell
sha256sum --check --ignore-missing checksums.txt
```

The check passed only if the output has the line `<file>: OK`. On macOS, the command also succeeds, without output, when it finds none of the files, for example because the download was renamed.

If your system has no `sha256sum`, use `shasum -a 256` with the same options. On Alpine and other systems with the `sha256sum` of BusyBox, which does not have these options, run:

```shell
grep ' <file>$' checksums.txt | sha256sum -c
```

In PowerShell, compare the output of `Get-FileHash <file>` with the line yourself; upper and lower case do not matter.

Then check that the vfox release workflow signed `checksums.txt`. This needs [cosign](https://docs.sigstore.dev/cosign/system_config/installation/) 2.4.2 or later, and works for v1.0.10 and later:

```shell
cosign verify-blob checksums.txt --bundle checksums.txt.sigstore.json --certificate-identity-regexp '^https://github[.]com/version-fox/vfox/[.]github/workflows/go-releaser[.]yml@refs/tags/v.+$' --certificate-oidc-issuer https://token.actions.githubusercontent.com
```

## 2. Hook vfox to your Shell

> [!WARNING] ⚠️ Warning
> Please select a command suitable for your Shell from below to execute!

<Tabs>
<TabItem label="Bash">

```shell
echo 'eval "$(vfox activate bash)"' >> ~/.bashrc
source ~/.bashrc
```

</TabItem>
<TabItem label="ZSH">

```shell
echo 'eval "$(vfox activate zsh)"' >> ~/.zshrc
```

</TabItem>
<TabItem label="Fish">

```shell
echo 'vfox activate fish | source' >> ~/.config/fish/config.fish
```

</TabItem>
<TabItem label="PowerShell">

Create PowerShell configuration:

```powershell
if (-not (Test-Path -Path $PROFILE)) { New-Item -Type File -Path $PROFILE -Force }; Add-Content -Path $PROFILE -Value 'Invoke-Expression "$(vfox activate pwsh)"'
```

If PowerShell prompts "cannot be loaded because the execution of scripts is disabled on this system", **run PowerShell as Administrator** and execute:

```powershell
Set-ExecutionPolicy -ExecutionPolicy RemoteSigned
```

Type `Y` and press Enter to confirm.

vfox can also complete its commands, flags, and [SDKs](../usage/core-commands.md#completion) <Badge type="tip" text=">= 1.1.2" vertical="middle" /> in PowerShell. The release archive contains `completions/powershell_autocomplete.ps1`; the Homebrew, DEB, and RPM packages do not install it. For archive or source installations, add a line to your `$PROFILE` that dot-sources the script from the extracted archive or repository checkout:

```powershell
. "C:\path\to\vfox\completions\powershell_autocomplete.ps1"
```

</TabItem>
<TabItem label="Clink & Cmder">

1. Find the scripts path:

    ```shell
    clink info | findstr scripts
    ```

2. Copy [clink_vfox.lua](https://github.com/version-fox/vfox/blob/main/internal/shell/clink_vfox.lua) to the scripts directory
3. Restart Clink or Cmder

</TabItem>
<TabItem label="Nushell">

> Requires Nushell 0.106.0+.

Add the hook to your Nushell configuration: <Badge type="tip" text=">= 1.1.1" vertical="middle" />

```shell
vfox activate nu $nu.default-config-dir | save --append $nu.config-path
```

Alternatively, you can directly generate and append the activation script without specifying a config directory: <Badge type="tip" text=">= 1.1.1" vertical="middle" />

```shell
vfox activate nu | save --append $nu.config-path
```

Or save the activation script to Nushell's vendor autoload directory: <Badge type="tip" text=">= 1.1.1" vertical="middle" />

```shell
mkdir ($nu.data-dir | path join "vendor/autoload")
vfox activate nu | save -f ($nu.data-dir | path join "vendor/autoload/vfox.nu")
```

::: tip 💡 Tip
The direct (`vfox activate nu | save --append ...`) and vendor autoload setups save a static snapshot of the activation script. Unlike the config-directory form, they do not automatically update when vfox is upgraded. When upgrading vfox:

- For vendor autoload configurations, re-running the command safely overwrites the file in place (`save -f`).
- For direct `$nu.config-path` configurations, remove the previous vfox hook block from `$nu.config-path` before re-appending to avoid duplicate hooks.
:::

</TabItem>
</Tabs>

## 3. Add a Plugin

**Command**: `vfox add <plugin-name>`

After installing vfox, you also need to install the corresponding plugin to manage SDK.

::: tip 💡 Tip
You can use the `vfox available` command to see all available plugins.
:::

```bash
vfox add nodejs
```

## 4. Install a Runtime

After the plugin is successfully installed, you can install the corresponding version of Node.js.

**Command**: `vfox install nodejs@<version>`

```bash
vfox install nodejs@21.5.0
```

::: warning ⚠️ About the Latest Version <Badge type="tip" text=">= 1.0.0" vertical="middle" />

For `install` and `use`, `latest` selects the first version the plugin has not marked as a pre-release. If all versions are marked, it selects the first one in the list. <Badge type="tip" text=">= 1.1.2" vertical="middle" /> **Using `latest` is not recommended for production.**

```bash
vfox install nodejs@latest
vfox use -g nodejs@latest
```

**Why not recommended?** `latest` always points to the current latest version, but new versions may introduce breaking changes or unstable features, which can easily cause compatibility issues in your project.

::: tip 💡 Recommended Approach
Always use exact version numbers to ensure project stability and reproducibility. You can use `vfox search nodejs` to query all available versions.
:::

::: tip 💡 Auto-install Plugin
`install` and `search` commands will automatically detect and install missing plugins.
:::

## 5. Switch Runtime

**Command**: `vfox use [-p -g -s] [--unlink] nodejs[@<version>]`

`vfox` supports three scopes, with version priority from high to low:

**Project > Session > Global > System**

::: info 📌 Default Behavior
**vfox defaults to Session level**. If you don't specify `-p` (project level) or `-g` (global) flags, using `vfox use` command is equivalent to `vfox use -s`. When you close the shell session, the Session level configuration is automatically cleaned up and destroyed.

**`vfox use` needs an activated shell** (`vfox activate`). Without one, it refuses on Unix-like systems and switches to Global level with a warning on Windows.
:::

### Scope Overview

| Scope | Command | SDK Path | Effective Range |
|-------|---------|----------|-----------------|
| **Project** | `vfox use -p` | `$PWD/.vfox/sdks` | Current project directory |
| **Session** | `vfox use -s` | `~/.vfox/tmp/<yyyymmdd>-<pid>` | Current Shell session |
| **Global** | `vfox use -g` | `~/.vfox/sdks` | Global |

In the home directory `$PWD/.vfox/sdks` is the global SDK path, so project links go to the session path there instead and the global links stay as they are.

::: info 📖 How It Works

vfox creates directory symlinks in different scopes pointing to actual SDK installation directories, and adds these paths to the `PATH` environment variable in priority order, enabling version switching.

**PATH Priority Example**:

```bash
# Project > Session > Global > System
$PWD/.vfox/sdks/nodejs/bin:~/.vfox/tmp/<yyyymmdd>-<pid>/nodejs/bin:~/.vfox/sdks/nodejs/bin:/usr/bin:...
```

:::

---

### Project (Project Scope)

::: tip 💡 Recommended
For project development, each project can have independent tool versions.
:::

**Usage**:

```bash
# Use nodejs in current project directory
vfox use -p nodejs@20.9.0
```

**After execution, vfox will**: <Badge type="tip" text=">= 1.0.0" vertical="middle" />

1. **Create directory symlinks**: Create a symlink in `$PWD/.vfox/sdks/nodejs` pointing to the actual installation directory
2. **Auto-add to .gitignore**: If a `.gitignore` file exists, vfox will automatically add the `.vfox/` directory to the ignore list to prevent committing to the repository
3. **Update PATH**: Insert `$PWD/.vfox/sdks/nodejs/bin` at the front of `PATH`
4. **Save configuration**: Write version information to `.vfox.toml` file

This way, when you execute `node` command in the project directory, Shell will find your project-level nodejs at the front of PATH, ensuring the version matches project requirements.

**Visual Example**:

```bash
# 1. Execute command
$ vfox use -p nodejs@20.9.0

# 2. View created symlink
$ ls -la .vfox/sdks/nodejs
lrwxr-xr-x  1 user  staff  nodejs -> /Users/user/.vfox/cache/nodejs/v-20.9.0/nodejs-20.9.0

# 3. View updated PATH
$ echo $PATH
/project/path/.vfox/sdks/nodejs/bin:/previous/paths:...
#                  ↑ Project-level nodejs at the front

# 4. View configuration file
$ cat .vfox.toml
[tools]
nodejs = "20.9.0"

# 5. Verify version (using project-level version)
$ node -v
v20.9.0
```

::: warning 💡 Highly Recommended
Commit `.vfox.toml` to your repository and add `.vfox` directory to `.gitignore`. This way team members can share version configuration.
:::

::: danger ⚠️ About the --unlink Parameter <Badge type="tip" text=">= 1.0.0" vertical="middle" />

If you don't want to create symlinks in the project directory, you can use the `--unlink` parameter:

```bash
vfox use -p --unlink nodejs@20.9.0
```

**Note**: After using `--unlink`, the Project scope downgrades to Session scope (configuration recorded in .vfox.toml but without creating symlinks). **We strongly recommend keeping the default behavior** (creating symlinks).
:::

#### Tool attributes <Badge type="tip" text=">= 1.1.2" vertical="middle" /> {#tool-attributes}

A tool in `.vfox.toml` can also be a table, with the version and attributes for its plugin:

```toml
[tools]
nodejs = "20.9.0"
alpha = { version = "1.0.0", flavor = "zts" }
```

`vfox install --all` passes the attributes to the plugin when it installs the version, and so does `vfox install alpha`, which takes the version from the project. The plugin also gets them when it sets the environment and when `vfox use` changes the version, which keeps them. Which attributes have an effect depends on the plugin, so see its documentation. If several scopes set the tool, only the attributes of the entry that sets the version are used.

`vfox` records the attributes in the receipt of the installed version (`.vfox-receipt.json`), which other users of the computer can read, so do not put a token or a password there. `vfox install --reinstall` uses the recorded attributes again. To install the version with other ones, uninstall it first.

---

### Session (Session Scope)

::: tip 💡 Temporary Testing
For temporarily testing a specific version, automatically expires when you close the current Shell window.
:::

**Usage**:

```bash
vfox use -s nodejs@18.0.0
```

::: warning 📝 Important Reminder

- **Session-level scoping**: `vfox use -s` only takes effect within the current shell session
- **Automatic cleanup**: When you close the shell window/session, the temporary directory and configuration are automatically cleaned up
- **Not affecting other sessions**: Changes only apply to the current session and do not affect other shell sessions or global settings
:::

When you close the Shell window, the temporary directory and configuration are cleaned up automatically, not affecting other Shell sessions.

---

### Global (Global Scope)

::: tip 💡 User-Level Default Version
For setting user-level default versions, available for all projects (unless overridden by Project or Session).
:::

**Usage**:

```bash
vfox use -g nodejs@21.5.0
```

## Demo

Text descriptions are not as intuitive as pictures. Let's see the demo directly!

![nodejs](/demo-full.gif)

## Quick Start Complete! 🎉

Congratulations on completing the `vfox` quick start! Now you can:

- ✅ Quickly install and switch between different versions of development tools
- ✅ Configure independent tool versions for your projects
- ✅ Temporarily test specific tool versions
- ✅ Share consistent development environment configuration with your team

**Next Steps**:

Use `vfox --help` to see more commands and options, or visit [All Commands](../usage/all-commands.md) to learn more features.
