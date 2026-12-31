# Uninstallation

This guide will help you completely remove `vfox` from your system.

## 1. Remove Shell Hooks

First, you need to remove the `vfox` activation commands from your shell configuration files.

::: warning
Please select the instructions appropriate for your Shell!
:::

::: details Bash

Open your `~/.bashrc` file and remove the following line:

```shell
eval "$(vfox activate bash)"
```

After saving the file, reload your shell configuration:

```shell
source ~/.bashrc
```

:::

::: details ZSH

Open your `~/.zshrc` file and remove the following line:

```shell
eval "$(vfox activate zsh)"
```

After saving the file, reload your shell configuration:

```shell
source ~/.zshrc
```

:::

::: details Fish

Open your `~/.config/fish/config.fish` file and remove the following line:

```shell
vfox activate fish | source
```

After saving the file, reload your shell configuration:

```shell
source ~/.config/fish/config.fish
```

:::

::: details PowerShell

Open your PowerShell profile. You can find its location by running:

```powershell
$PROFILE
```

Common locations:

- `C:\Users\<username>\Documents\PowerShell\Microsoft.PowerShell_profile.ps1` (PowerShell 7+)
- `C:\Users\<username>\Documents\WindowsPowerShell\Microsoft.PowerShell_profile.ps1` (Windows PowerShell)

Remove the following line from the profile:

```powershell
Invoke-Expression "$(vfox activate pwsh)"
```

After saving the file, reload your PowerShell profile:

```powershell
. $PROFILE
```

:::

::: details Clink & Cmder

1. Find the scripts path:

   ```shell
   clink info | findstr scripts
   ```

2. Remove the `clink_vfox.lua` file from the scripts directory
3. Restart Clink or Cmder

:::

::: details Nushell

Depending on the configuration method used:

- **Config directory setup**: Open your Nushell configuration file (shown by `$nu.config-path`) and remove the line sourcing `vfox.nu`. Then delete the generated `vfox.nu` file:

  ```shell
  rm ($nu.default-config-dir | path join "vfox.nu")
  ```

- **Direct configuration** <Badge type="tip" text=">= 1.1.1" vertical="middle" />: Open your Nushell configuration file (shown by `$nu.config-path`) and remove the appended `vfox` activation script block.
- **Vendor autoload** <Badge type="tip" text=">= 1.1.1" vertical="middle" />: Delete the activation script from the vendor autoload directory:

  ```shell
  rm ($nu.data-dir | path join "vendor/autoload/vfox.nu")
  ```

:::

## 1.1. Unset Global SDK Versions

On Windows, `vfox use -g` writes each SDK's `PATH` entry and variables (such as `JAVA_HOME`) to the user environment. `vfox unuse -g` removes them. Run it for every SDK you enabled globally, while `vfox` is still installed:

```shell
vfox list
vfox unuse -g java
vfox unuse -g nodejs
```

Replace the names with the SDKs `vfox list` shows. Deleting `~/.vfox` first leaves those entries pointing at a directory that is gone. If that already happened, remove each entry under `~\.vfox\sdks` (or `~\.version-fox\sdks`) from the user `Path`, and remove the user variables whose values point under `~\.vfox\sdks` (or `~\.version-fox\sdks`), in **System Properties** > **Environment Variables**.

## 2. Uninstall vfox Binary

Remove the `vfox` executable from your system.

### Windows

::: details Scoop

```shell
scoop uninstall vfox
```

:::

::: details winget

```shell
winget uninstall vfox
```

:::

::: details Setup Installer

1. Open **Settings** > **Apps** > **Installed apps** (or **Control Panel** > **Programs** > **Uninstall a program**)
2. Find **vfox** in the list
3. Click **Uninstall** and follow the wizard

:::

::: details MSIX Bundle <Badge type="tip" text=">= 1.0.13" vertical="middle" />

```powershell
Get-AppxPackage *vfox* | Remove-AppxPackage
```

Alternatively open **Settings** > **Apps** > **Installed apps**, select **vfox** and click **Uninstall**. Uninstalling also removes the `vfox` app execution alias.

:::

::: details Manual Installation

1. Delete the directory where you extracted vfox
2. Remove the `vfox` installation directory from your `PATH` environment variable:
   - Open **System Properties** > **Environment Variables**
   - Find `Path` in **User variables** or **System variables**
   - Remove the entry pointing to the vfox directory
   - Click **OK** to save

:::

### Unix-like

::: details Homebrew

```shell
brew uninstall vfox
```

:::

::: details APT

```shell
sudo apt-get remove vfox
```

To also remove the repository configuration (legacy format):

```shell
sudo rm /etc/apt/sources.list.d/versionfox.list
```

If using DEB822 format:

```shell
sudo rm /etc/apt/sources.list.d/versionfox.sources
```

:::

::: details YUM

```shell
sudo yum remove vfox
```

To also remove the repository configuration:

```shell
sudo rm /etc/yum.repos.d/versionfox.repo
```

:::

::: details Manual Installation

Remove the vfox binary:

```shell
sudo rm /usr/local/bin/vfox
```

If you installed it with `install.sh --user`, the binary is in your home directory:

```shell
rm ~/.local/bin/vfox
```

:::

## 3. Clean Up vfox Data (Optional)

If you want to completely remove all data stored by `vfox`, including installed SDKs, plugins, and configuration files:

::: warning
This will permanently delete all SDK versions you installed through vfox!
:::

### Remove vfox Data Directory

```shell
rm -rf ~/.vfox
```

In PowerShell, `rm` is `Remove-Item` and has no `-rf`. Use:

```powershell
Remove-Item -Recurse -Force "$HOME\.vfox"
```

::: tip
vfox versions before 1.0.0 used `~/.version-fox` instead. If that directory still exists and contains any of `plugin`, `temp`, `tmp`, `sdks`, `config.yaml`, `projects`, `.vfox.toml`, `vfox.toml`, or `.tool-versions`, vfox keeps using it, so remove it as well.
:::

This directory contains:

- Installed SDK versions
- Plugin files
- Configuration files
- Global `.vfox.toml` file
- Cache and temporary files

## Verify Uninstallation

To verify that `vfox` has been completely removed:

```shell
which vfox
# or
vfox --version
```

Both commands should return "command not found" or similar error messages.

PowerShell and cmd have no `which`. In PowerShell, use:

```powershell
Get-Command vfox
# or
vfox --version
```

In cmd, use:

```cmd
where vfox
```

`Get-Command` should report that the term is not recognized, `where` should report that it could not find files for the given pattern, and `vfox --version` should fail to start.

## Troubleshooting

### vfox command still works after uninstallation

- Make sure you have closed and reopened all terminal windows after removing the shell hooks
- Check if there are multiple shell configuration files (e.g., `.bash_profile`, `.profile`, `.bashrc`) and ensure the vfox activation line is removed from all of them
- On Windows, restart your computer to ensure all environment variable changes take effect

### SDKs installed via vfox still appear in PATH

- Check if you have a `.vfox.toml` file in your current directory or home directory
- Remove the vfox data directory as described in step 3 above
- On Windows, the leftover entries are the SDK directories under `~\.vfox\sdks` (or `~\.version-fox\sdks`) in the user `Path`, plus the user variables whose values point under `~\.vfox\sdks` (or `~\.version-fox\sdks`, such as `JAVA_HOME`). `vfox unuse -g` removes them while `vfox` is still installed. After the data directory is gone, remove those entries by hand in **System Properties** > **Environment Variables**
