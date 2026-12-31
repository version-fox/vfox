# 卸载

本指南将帮助您从系统中完全删除 `vfox`。

## 1. 移除 Shell 钩子

首先，您需要从 Shell 配置文件中删除 `vfox` 激活命令。

::: warning 注意!!!!!
请选择适合您 Shell 的说明！
:::

::: details Bash

打开您的 `~/.bashrc` 文件并删除以下行：

```shell
eval "$(vfox activate bash)"
```

保存文件后，重新加载您的 shell 配置：

```shell
source ~/.bashrc
```

:::

::: details ZSH

打开您的 `~/.zshrc` 文件并删除以下行：

```shell
eval "$(vfox activate zsh)"
```

保存文件后，重新加载您的 shell 配置：

```shell
source ~/.zshrc
```

:::

::: details Fish

打开您的 `~/.config/fish/config.fish` 文件并删除以下行：

```shell
vfox activate fish | source
```

保存文件后，重新加载您的 shell 配置：

```shell
source ~/.config/fish/config.fish
```

:::

::: details PowerShell

打开您的 PowerShell 配置文件。您可以通过运行以下命令找到其位置：

```powershell
$PROFILE
```

常见位置：

- `C:\Users\<用户名>\Documents\PowerShell\Microsoft.PowerShell_profile.ps1` (PowerShell 7+)
- `C:\Users\<用户名>\Documents\WindowsPowerShell\Microsoft.PowerShell_profile.ps1` (Windows PowerShell)

从配置文件中删除以下行：

```powershell
Invoke-Expression "$(vfox activate pwsh)"
```

保存文件后，重新加载您的 PowerShell 配置文件：

```powershell
. $PROFILE
```

:::

::: details Clink & Cmder

1. 找到脚本存放路径：

   ```shell
   clink info | findstr scripts
   ```

2. 从脚本目录中删除 `clink_vfox.lua` 文件
3. 重启 Clink 或 Cmder

:::

::: details Nushell

根据您采用的配置方式：

- **配置目录方式**：打开您的 Nushell 配置文件（位置由 `$nu.config-path` 显示）并删除引用 `vfox.nu` 的行。然后删除生成的 `vfox.nu` 文件：

  ```shell
  rm ($nu.default-config-dir | path join "vfox.nu")
  ```

- **直接写入配置方式** <Badge type="tip" text=">= 1.1.1" vertical="middle" />：打开您的 Nushell 配置文件（位置由 `$nu.config-path` 显示）并删除追加的 `vfox` 激活脚本代码块。
- **Vendor autoload 方式** <Badge type="tip" text=">= 1.1.1" vertical="middle" />：删除 vendor autoload 目录下的激活脚本：

  ```shell
  rm ($nu.data-dir | path join "vendor/autoload/vfox.nu")
  ```

:::

## 1.1. 取消全局 SDK 版本

在 Windows 上，`vfox use -g` 会把每个 SDK 的 `PATH` 条目和变量（例如 `JAVA_HOME`）写入用户环境变量。`vfox unuse -g` 会把它们移除。在 `vfox` 还没卸载之前，对每个全局启用的 SDK 执行：

```shell
vfox list
vfox unuse -g java
vfox unuse -g nodejs
```

把名称换成 `vfox list` 列出的 SDK。先删除 `~/.vfox` 会让这些条目指向一个已经不存在的目录。如果已经删过，请在 **系统属性** > **环境变量** 里，从用户 `Path` 中删除 `~\.vfox\sdks`（或 `~\.version-fox\sdks`）下的每一项，并删除值指向 `~\.vfox\sdks`（或 `~\.version-fox\sdks`）下的用户变量。

## 2. 卸载 vfox 二进制文件

从系统中删除 `vfox` 可执行文件。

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

::: details Setup 安装器

1. 打开 **设置** > **应用** > **已安装的应用**（或 **控制面板** > **程序** > **卸载程序**）
2. 在列表中找到 **vfox**
3. 点击 **卸载** 并按照向导操作

:::

::: details MSIX 安装包 <Badge type="tip" text=">= 1.0.13" vertical="middle" />

```powershell
Get-AppxPackage *vfox* | Remove-AppxPackage
```

也可以在 **设置** > **应用** > **已安装的应用** 中选择 **vfox** 并点击 **卸载**。卸载会同时移除 `vfox` 的应用执行别名。

:::

::: details 手动安装

1. 删除您解压 vfox 的目录
2. 从 `PATH` 环境变量中删除 `vfox` 安装目录：
   - 打开 **系统属性** > **环境变量**
   - 在 **用户变量** 或 **系统变量** 中找到 `Path`
   - 删除指向 vfox 目录的条目
   - 点击 **确定** 保存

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

同时删除仓库配置（传统格式）：

```shell
sudo rm /etc/apt/sources.list.d/versionfox.list
```

如果使用 DEB822 格式：

```shell
sudo rm /etc/apt/sources.list.d/versionfox.sources
```

:::

::: details YUM

```shell
sudo yum remove vfox
```

同时删除仓库配置：

```shell
sudo rm /etc/yum.repos.d/versionfox.repo
```

:::

::: details 手动安装

删除 vfox 二进制文件：

```shell
sudo rm /usr/local/bin/vfox
```

如果您使用 `install.sh --user` 安装，二进制文件位于用户目录：

```shell
rm ~/.local/bin/vfox
```

:::

## 3. 清理 vfox 数据（可选）

如果您想完全删除 `vfox` 存储的所有数据，包括已安装的 SDK、插件和配置文件：

::: warning 警告
这将永久删除您通过 vfox 安装的所有 SDK 版本！
:::

### 删除 vfox 数据目录

```shell
rm -rf ~/.vfox
```

在 PowerShell 中，`rm` 是 `Remove-Item`，没有 `-rf`。请改用：

```powershell
Remove-Item -Recurse -Force "$HOME\.vfox"
```

::: tip 提示
vfox 1.0.0 之前使用的目录是 `~/.version-fox`。如果该目录仍然存在且包含 `plugin`、`temp`、`tmp`、`sdks`、`config.yaml`、`projects`、`.vfox.toml`、`vfox.toml` 或 `.tool-versions` 中的任意一项，vfox 会继续使用它，请一并删除。
:::

此目录包含：

- 已安装的 SDK 版本
- 插件文件
- 配置文件
- 全局 `.vfox.toml` 文件
- 缓存和临时文件

## 验证卸载

要验证 `vfox` 是否已完全删除：

```shell
which vfox
# 或
vfox --version
```

两个命令都应该返回"command not found"或类似的错误消息。

PowerShell 和 cmd 没有 `which` 命令。在 PowerShell 中请使用：

```powershell
Get-Command vfox
# 或
vfox --version
```

在 cmd 中请使用：

```cmd
where vfox
```

`Get-Command` 应提示无法将该项识别为 cmdlet、函数、脚本文件或可运行程序的名称，`where` 应提示找不到符合指定模式的文件，`vfox --version` 应无法启动。

## 故障排除

### 卸载后 vfox 命令仍然有效

- 确保在删除 shell 钩子后关闭并重新打开所有终端窗口
- 检查是否有多个 shell 配置文件（例如 `.bash_profile`、`.profile`、`.bashrc`），并确保从所有文件中删除 vfox 激活行
- 在 Windows 上，重新启动计算机以确保所有环境变量更改生效

### 通过 vfox 安装的 SDK 仍然出现在 PATH 中

- 检查当前目录或主目录中是否有 `.vfox.toml` 文件
- 按照上述步骤 3 中的说明删除 vfox 数据目录
- 在 Windows 上，残留的是用户 `Path` 里 `~\.vfox\sdks`（或 `~\.version-fox\sdks`）下的 SDK 目录，以及值指向 `~\.vfox\sdks`（或 `~\.version-fox\sdks`）下的用户变量（例如 `JAVA_HOME`）。`vfox` 还在时，`vfox unuse -g` 会移除它们。数据目录已经删除之后，请在 **系统属性** > **环境变量** 中手动删除这些条目
