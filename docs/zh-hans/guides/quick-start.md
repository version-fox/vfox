# 快速入门

这里以 `Nodejs` 为例，介绍如何使用 `vfox`。

## 1. 安装 vfox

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
<TabItem label="Setup 安装器">

前往 [Releases](https://github.com/version-fox/vfox/releases) 页面下载最新版本的 `setup` 安装器，然后按照安装向导进行安装。

</TabItem>
<TabItem label="MSIX 安装包">

前往 [Releases](https://github.com/version-fox/vfox/releases) 页面下载最新版本的 `.msixbundle` 安装包，然后通过[应用安装程序](https://learn.microsoft.com/windows/msix/app-installer/installing-apps-pkg)或 PowerShell 进行安装： <Badge type="tip" text=">= 1.0.13" vertical="middle" />

```powershell
Add-AppxPackage -Path .\vfox_<version>_windows.msixbundle
```

安装包会为 `vfox.exe` 注册[应用执行别名](https://learn.microsoft.com/windows/apps/desktop/modernize/desktop-to-uwp-extensions)，因此安装完成后 `vfox` 命令即可直接使用，无需手动配置 PATH。要求 Windows 10（1809+）或 Windows Server 2025 及以上版本。

::: warning ⚠️ 关于未签名包
目前发布的 `.msixbundle` 安装包是未签名的，Windows 会拒绝安装未签名包。请先使用自己的证书对安装包重新签名，详细步骤参见 [MSIX 安装包](./msix.md)。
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

如果之前创建的 `versionfox.sources` 中没有 `Trusted: yes` 这一行，`sudo apt-get update` 会报错 `does not have a Release file`。请在现有文件中添加这一行：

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
<TabItem label="安装脚本">

```shell
curl -sSL https://raw.githubusercontent.com/version-fox/vfox/main/install.sh | bash
```

**用户级安装（无需 sudo）**

如果你想将 `vfox` 安装到用户目录（`~/.local/bin`）而不是系统范围内，可以使用 `--user` 标志。这对于没有 sudo 访问权限的环境特别有用：

```shell
curl -sSL https://raw.githubusercontent.com/version-fox/vfox/main/install.sh | bash -s -- --user
```

此命令将：

- 将 `vfox` 安装到 `~/.local/bin`（无需 sudo）
- 如果目录不存在，会自动创建
- 提供将 `~/.local/bin` 添加到 `PATH` 的说明

**安装指定版本** <Badge type="tip" text=">= 1.0.11" vertical="middle" />

默认情况下安装脚本会安装最新的 GitHub Release。如果想安装指定版本，可以使用 `--version` 参数（版本号可带或不带前缀 `v`）：

```shell
curl -sSL https://raw.githubusercontent.com/version-fox/vfox/main/install.sh | bash -s -- --version 1.1.1
```

`--version` 可以与 `--user` 组合使用，例如：

```shell
curl -sSL https://raw.githubusercontent.com/version-fox/vfox/main/install.sh | bash -s -- --user --version 1.1.1
```

**使用镜像源安装** <Badge type="tip" text=">= 1.0.12" vertical="middle" />

如果 GitHub 访问速度较慢或被限制，可以通过代理镜像下载安装脚本和 vfox 文件。将 `https://gh-proxy.org/` 替换为你可用的镜像地址：

```shell
curl -sSL https://gh-proxy.org/https://raw.githubusercontent.com/version-fox/vfox/main/install.sh | bash -s -- --vfox-installer-github-base-url="https://gh-proxy.org/https://github.com"
```

注意：安装脚本本身也托管在 GitHub，因此 curl 需要通过镜像下载脚本；参数 `--vfox-installer-github-base-url` 则控制脚本执行后 vfox 二进制文件和 API 请求的下载地址。对于 gh-proxy 这类镜像，参数值应包含被代理的 GitHub 主机（例如 `https://gh-proxy.org/https://github.com`）。镜像还必须提供该版本的 `checksums.txt`，且其中包含该归档文件的条目；对于 v1.0.10 及更高版本，还必须提供 `checksums.txt.sigstore.json`，缺少该文件时，即使没有安装 cosign，脚本也会停止。 <Badge type="tip" text=">= 1.1.2" vertical="middle" />脚本需要 `sha256sum` 或 `shasum` 来校验归档文件。

插件清单由注册表提供。升级、下载清单中的 GitHub 归档 <Badge type="tip" text=">= 1.1.1" vertical="middle" />，以及下载插件返回的 GitHub SDK 归档 <Badge type="tip" text=">= 1.1.2" vertical="middle" /> 时，使用 GitHub 镜像。

```sh
vfox config registry.address https://rawcdn.githack.com/version-fox/vfox-plugins/main/plugins
vfox config github.baseUrl https://gh-proxy.org/https://github.com
```

如果 sudo 使用 root 的主目录，请为 root 配置镜像：`sudo vfox config github.baseUrl https://gh-proxy.org/https://github.com`。

</TabItem>
</Tabs>

### 检查下载的文件 {#check-download}

安装脚本会自动校验归档文件。对于 v1.0.10 及更高版本，如果 `PATH` 中有 cosign，还会检查 `checksums.txt` 的签名；v1.0.8 及更早的版本仅校验 SHA-256 后即安装。如需检查从 [Releases](https://github.com/version-fox/vfox/releases) 页面下载的 `.tar.gz`、`.zip`、`.deb` 或 `.rpm` 文件，请将同一版本的 `checksums.txt` 和 `checksums.txt.sigstore.json` 下载到同一目录，并在该目录中运行以下命令。`checksums.txt` 中不包含 `setup` 安装器和 `.msixbundle` 安装包。

将文件与 `checksums.txt` 中对应的条目进行比对：

```shell
sha256sum --check --ignore-missing checksums.txt
```

只有输出中包含 `<file>: OK` 这一行时，才表示校验通过。在 macOS 上，如果没有找到任何文件（例如下载的文件被重命名），该命令也会成功退出，且没有任何输出。

如果系统中没有 `sha256sum`，请使用 `shasum -a 256`，选项相同。Alpine 等系统使用 BusyBox 的 `sha256sum`，它不支持这些选项，请运行：

```shell
grep ' <file>$' checksums.txt | sha256sum -c
```

在 PowerShell 中，请自行将 `Get-FileHash <file>` 的输出与该条目进行比对，不区分大小写。

然后检查 `checksums.txt` 是否由 vfox 的发布工作流签名。这需要 2.4.2 或更高版本的 [cosign](https://docs.sigstore.dev/cosign/system_config/installation/)，适用于 v1.0.10 及更高版本：

```shell
cosign verify-blob checksums.txt --bundle checksums.txt.sigstore.json --certificate-identity-regexp '^https://github[.]com/version-fox/vfox/[.]github/workflows/go-releaser[.]yml@refs/tags/v.+$' --certificate-oidc-issuer https://token.actions.githubusercontent.com
```

## 2. 挂载 vfox 到 Shell

> [!WARNING] ⚠️注意
> 请根据你使用的 Shell 类型，选择对应的配置方式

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

创建 PowerShell 配置：

```powershell
if (-not (Test-Path -Path $PROFILE)) { New-Item -Type File -Path $PROFILE -Force }; Add-Content -Path $PROFILE -Value 'Invoke-Expression "$(vfox activate pwsh)"'
```

如果 PowerShell 提示「在此系统上禁止运行脚本」，请**以管理员身份运行 PowerShell** 并执行：

```powershell
Set-ExecutionPolicy -ExecutionPolicy RemoteSigned
```

输入 `Y` 后按回车确认。

vfox 还可以在 PowerShell 中补全它的命令、选项和 [SDK](../usage/core-commands.md#completion) <Badge type="tip" text=">= 1.1.2" vertical="middle" />。发布压缩包中包含 `completions/powershell_autocomplete.ps1`，Homebrew、DEB 和 RPM 软件包不会安装它。如果通过压缩包或源码安装，请在 `$PROFILE` 中添加一行，以点号（`.`）加载解压后的压缩包或源码目录中的脚本：

```powershell
. "C:\path\to\vfox\completions\powershell_autocomplete.ps1"
```

</TabItem>
<TabItem label="Clink & Cmder">

1. 找到脚本存放路径：

    ```shell
    clink info | findstr scripts
    ```

2. 复制 [clink_vfox.lua](https://github.com/version-fox/vfox/blob/main/internal/shell/clink_vfox.lua) 到脚本目录
3. 重启 Clink 或 Cmder

</TabItem>
<TabItem label="Nushell">

> 需要 Nushell 0.106.0+。

将 Hook 添加到 Nushell 配置文件： <Badge type="tip" text=">= 1.1.1" vertical="middle" />

```shell
vfox activate nu $nu.default-config-dir | save --append $nu.config-path
```

或者直接生成激活脚本并追加到配置中（无需指定配置目录参数）： <Badge type="tip" text=">= 1.1.1" vertical="middle" />

```shell
vfox activate nu | save --append $nu.config-path
```

也可以将激活脚本保存到 Nushell 的 vendor autoload 目录： <Badge type="tip" text=">= 1.1.1" vertical="middle" />

```shell
mkdir ($nu.data-dir | path join "vendor/autoload")
vfox activate nu | save -f ($nu.data-dir | path join "vendor/autoload/vfox.nu")
```

::: tip 💡 提示
直接追加（`vfox activate nu | save --append ...`）以及 vendor autoload 方式生成的是激活脚本的静态快照。与配置目录方式不同，它们在升级 vfox 时不会自动更新。升级 vfox 时：

- 对于 vendor autoload 配置，重新运行该命令即可安全覆盖原文件（`save -f`）。
- 对于直接追加到 `$nu.config-path` 的配置，在重新追加前需先从 `$nu.config-path` 中移除原有的 vfox hook 代码块，以避免重复添加 hook。
:::

</TabItem>
</Tabs>

## 3. 添加插件

**命令**: `vfox add <plugin-name>`

安装了 vfox 后，您还需要安装相应的插件才能管理 SDK。

::: tip 💡提示
可以使用 `vfox available` 命令查看所有可用插件。
:::

```bash
vfox add nodejs
```

## 4. 安装运行时

在插件成功安装之后，您就可以安装对应版本的 Node.js 了。

**命令**: `vfox install nodejs@<version>`

```bash
vfox install nodejs@21.5.0
```

::: warning ⚠️ Latest 版本说明 <Badge type="tip" text=">= 1.0.0" vertical="middle" />

在 `install` 和 `use` 命令中，`latest` 会选取插件返回的列表中第一个未标为预发布版的版本。如果所有版本都标为预发布版，则选取第一项。 <Badge type="tip" text=">= 1.1.2" vertical="middle" />**不推荐在生产环境使用 `latest`。**

```bash
vfox install nodejs@latest
vfox use -g nodejs@latest
```

**为什么不推荐？** `latest` 会指向当前最新版本，但新版本可能包含破坏性变更或不稳定特性，容易导致项目出现兼容性问题。

::: tip 💡 推荐做法
始终使用准确的版本号，以确保项目的稳定性和可复现性。可通过 `vfox search nodejs` 查询所有可用版本。
:::

::: tip 💡 自动安装插件
`install` 和 `search` 命令会自动检测并安装缺失的插件。
:::

## 5. 切换运行时

**命令**: `vfox use [-p -g -s] [--unlink] nodejs[@<version>]`

`vfox` 支持三种作用域，版本优先级从高到低为：

**Project > Session > Global > System**

::: info 📌 默认行为
**vfox 默认是 Session 级别**。如果不指定 `-p`（项目级）或 `-g`（全局）标志，直接使用 `vfox use` 命令等同于 `vfox use -s`。关闭 Shell 会话时，Session 级别的配置会自动清理销毁。

**`vfox use` 需要已激活的 Shell**（`vfox activate`）。在未激活的 Shell 中，它在 Unix-like 系统上会拒绝执行，在 Windows 上会给出警告并切换到 Global 级别。
:::

### 作用域概览

| 作用域         | 命令            | SDK 路径                   | 作用范围        |
|-------------|---------------|--------------------------|-------------|
| **Project** | `vfox use -p` | `$PWD/.vfox/sdks`        | 当前项目目录      |
| **Session** | `vfox use -s` | `~/.vfox/tmp/<yyyymmdd>-<pid>` | 当前 Shell 会话 |
| **Global**  | `vfox use -g` | `~/.vfox/sdks`           | 全局生效        |

在用户主目录中，`$PWD/.vfox/sdks` 就是全局 SDK 路径，因此 Project 作用域的链接会改为放到 Session 路径下，全局链接保持不变。

::: info 📖 工作原理

vfox 通过在不同作用域创建目录软链来指向实际 SDK 安装目录，并将这些路径按优先级添加到 `PATH` 环境变量中，实现版本切换。

**PATH 优先级示例**：

```bash
# Project > Session > Global > System
$PWD/.vfox/sdks/nodejs/bin:~/.vfox/tmp/<yyyymmdd>-<pid>/nodejs/bin:~/.vfox/sdks/nodejs/bin:/usr/bin:...
```

:::

---

### Project（项目作用域）

::: tip 💡 推荐
用于项目开发，每个项目可以有独立的工具版本。
:::

**用法**：

```bash
# 在当前项目目录下使用 nodejs
vfox use -p nodejs@20.9.0
```

**执行后，vfox 会做如下操作**： <Badge type="tip" text=">= 1.0.0" vertical="middle" />

1. **创建目录软链**：在 `$PWD/.vfox/sdks/nodejs` 下创建符号链接，指向实际安装目录
2. **主动添加.gitignore**: 如果检测到存在 `.gitignore` 文件，vfox 会自动将 `.vfox/` 目录添加到忽略列表中，防止提交到代码仓库中
3. **更新 PATH**：将 `$PWD/.vfox/sdks/nodejs/bin` 插入到 `PATH` 的最前面
4. **保存配置**：将版本信息写入 `.vfox.toml` 文件

这样当你在该项目目录执行 `node` 命令时，Shell 会从 PATH 最前面查找到你的项目级 nodejs，确保版本符合项目要求。

**可视化示例**：

```bash
# 1. 执行命令
$ vfox use -p nodejs@20.9.0

# 2. 查看创建的符号链接
$ ls -la .vfox/sdks/nodejs
lrwxr-xr-x  1 user  staff  nodejs -> /Users/user/.vfox/cache/nodejs/v-20.9.0/nodejs-20.9.0

# 3. 查看更新的 PATH
$ echo $PATH
/project/path/.vfox/sdks/nodejs/bin:/previous/paths:...
#                  ↑ 项目级 nodejs 在最前面

# 4. 查看配置文件
$ cat .vfox.toml
[tools]
nodejs = "20.9.0"

# 5. 验证版本（使用的是项目级版本）
$ node -v
v20.9.0
```

::: warning 💡 强烈推荐
将 `.vfox.toml` 提交到代码仓库，将 `.vfox` 目录添加到 `.gitignore`。这样团队成员可以共享版本配置。
:::

::: danger ⚠️ 关于 --unlink 参数 <Badge type="tip" text=">= 1.0.0" vertical="middle" />

如果不想在项目目录创建符号链接，可以使用 `--unlink` 参数：

```bash
vfox use -p --unlink nodejs@20.9.0
```

**注意**：使用 `--unlink` 后，Project 作用域会降级为 Session 作用域（配置记录在 .vfox.toml 但不创建软链），**强烈建议保持默认行为**（创建软链）。
:::

#### 工具属性 <Badge type="tip" text=">= 1.1.2" vertical="middle" /> {#tool-attributes}

`.vfox.toml` 中的工具也可以写成表，包含版本以及传给插件的属性：

```toml
[tools]
nodejs = "20.9.0"
alpha = { version = "1.0.0", flavor = "zts" }
```

`vfox install --all` 安装该版本时会把这些属性传给插件，从项目配置中读取版本的 `vfox install alpha` 也一样。插件在设置环境时，以及 `vfox use` 切换版本时（它会保留这些属性），也会收到这些属性。哪些属性有效取决于插件，请查看插件的文档。如果多个作用域都设置了该工具，只使用提供版本的那一项的属性。

`vfox` 会把这些属性记录在已安装版本的回执（`.vfox-receipt.json`）里，而这台电脑上的其他用户可以读取它，所以不要在属性中写入令牌或密码。`vfox install --reinstall` 会再次使用记录的属性。如果要用其他属性安装该版本，请先卸载它。

---

### Session（会话作用域）

::: tip 💡 临时测试
用于临时测试特定版本，关闭当前 Shell 窗口时自动失效。
:::

**用法**：

```bash
vfox use -s nodejs@18.0.0
```

::: warning 📝 重要提醒

- **会话级别作用域**：`vfox use -s` 只在当前 Shell 会话内生效
- **自动清理**：关闭 Shell 窗口/会话时，临时目录及配置随之自动清理
- **不影响其他会话**：变更仅对当前会话有效，不会影响其他 Shell 会话或全局设置
:::

---

### Global（全局作用域）

::: tip 💡 用户级默认版本
用于设置用户级别的默认版本，所有项目都可使用（除非被 Project 或 Session 覆盖）。
:::

**用法**：

```bash
vfox use -g nodejs@21.5.0
```

## 效果演示

文字表达不如图片直观，直接看效果演示！

![nodejs](/demo-full.gif)

## 完成快速入门！🎉

恭喜你完成了 `vfox` 的快速上手！现在你可以：

- ✅ 快速安装和切换不同版本的开发工具
- ✅ 为项目配置独立的工具版本
- ✅ 临时测试特定的工具版本
- ✅ 与团队共享一致的开发环境配置

**下一步：**

使用 `vfox --help` 查看更多命令和选项，或访问 [全部命令](../usage/all-commands.md) 了解更多功能。
