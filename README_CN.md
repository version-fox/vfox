<p style="" align="center">
  <img src="./logo.png" alt="Logo" width="250" height="250">
</p>

# vfox

[![Go Report Card](https://img.shields.io/badge/go%20report-A+-brightgreen.svg?style=for-the-badge)](https://goreportcard.com/report/github.com/version-fox/vfox)
[![GitHub License](https://img.shields.io/github/license/version-fox/vfox?style=for-the-badge)](LICENSE)
[![GitHub Release](https://img.shields.io/github/v/release/version-fox/vfox?display_name=tag&style=for-the-badge)](https://github.com/version-fox/vfox/releases)
[![组织动态](https://img.shields.io/badge/askworld.dev-org%20activity-A61487?style=for-the-badge)](https://askworld.dev/s/4d6n1q0u)

[[English]](./README.md)  [[中文文档]](./README_CN.md)

如果你经常需要在**各种开发项目之间切换**，而这些项目又各自**需要不同的运行环境**，尤其是不同的运行时版本或环境库, 或者
**厌倦了各种繁琐的环境配置**，那么 `vfox` 就是你的不二选择。

## 介绍

`vfox` 是一个跨平台版本管理器（类似于 `nvm`、`fvm`、`sdkman`、`asdf-vm` 等），可通过插件扩展。它允许您通过命令行快速安装和切换所需的环境。

## 为什么选择 vfox？

- **跨平台支持**（**Windows**、Linux、macOS）
- 使用**一致的命令**管理所有语言
- 支持**不同项目不同版本**、**不同Shell不同版本**以及**全局版本**
- 简单的**插件系统**可添加对所选运行时的支持
- 在您切换项目时, 帮您**自动切换**运行时版本
- 支持现有配置文件 `.node-version`、`.nvmrc`、`.sdkmanrc`，以方便迁移
- 支持常用 Shell（Powershell、Bash、ZSH、Fish、Clink），并提供补全功能

## 演示

[![asciicast](./docs/public/demo.svg)](https://asciinema.org/a/650100)

## 快速入门

> 详细的安装指南请参见 [快速入门](https://vfox.dev/zh-hans/guides/quick-start.html)

### 1.选择一个适合你的[安装方式](https://vfox.dev/zh-hans/guides/quick-start.html#_1-%E5%AE%89%E8%A3%85-vfox)

### 2. ⚠️ **挂载vfox到你的 Shell (从下面选择一条适合你 shell 的命令)** ⚠️

```bash
echo 'eval "$(vfox activate bash)"' >> ~/.bashrc
echo 'eval "$(vfox activate zsh)"' >> ~/.zshrc
echo 'vfox activate fish | source' >> ~/.config/fish/config.fish

# 对于 PowerShell
if (-not (Test-Path -Path $PROFILE)) { New-Item -Type File -Path $PROFILE -Force }; Add-Content -Path $PROFILE -Value 'Invoke-Expression "$(vfox activate pwsh)"'

# 对于 Clink:
# 1. 安装 clink: https://github.com/chrisant996/clink/releases
#    或者安装 cmder: https://github.com/cmderdev/cmder/releases
# 2. 找到脚本路径: clink info | findstr scripts
# 3. 复制 internal/shell/clink_vfox.lua 到脚本路径

# 对于 Nushell:
vfox activate nu $nu.default-config-dir | save --append $nu.config-path
```

> 请记住重启你的 Shell 以应用更改。

Fish 补全支持命令、选项以及 SDK 及其已安装的版本。Homebrew、DEB 和 RPM 软件包会自动安装补全脚本。
如果通过压缩包或源码安装，请在解压后的目录或仓库目录中运行：

```fish
mkdir -p ~/.config/fish/completions
cp completions/vfox.fish ~/.config/fish/completions/vfox.fish
```

PowerShell 补全会在输入时读取 vfox 的命令、选项和 SDK。发布压缩包中包含 `completions/powershell_autocomplete.ps1`（Homebrew、DEB 和 RPM 软件包不会安装它）。如果通过压缩包或源码安装，请在 PowerShell 配置文件（`$PROFILE`）中添加一行，以点号（`.`）加载解压后的压缩包或源码目录中的脚本：

```powershell
. "C:\path\to\vfox\completions\powershell_autocomplete.ps1"
```

### 3.添加插件

```bash
vfox add nodejs
```

### 4. 安装运行时

```bash
vfox install nodejs@21.5.0
```

### 5. 切换运行时

```bash
$ vfox use nodejs@21.5.0
$ node -v
21.5.0
```

## 完整文档

请浏览 [vfox.dev](https://vfox.dev) 查看完整文档。

## 目前支持的插件

> 如果您已经安装了 `vfox`，您可以使用 `vfox available` 命令查看所有可用的插件。

请看 [可用插件列表](https://vfox.dev/zh-hans/plugins/available.html)

## 贡献者

> 感谢以下贡献者对本项目的贡献。🎉🎉🙏🙏

<a href="https://github.com/version-fox/vfox/graphs/contributors">
  <img src="https://contrib.rocks/image?repo=version-fox/vfox" alt="vfox 贡献者" />
</a>

## 参与贡献

欢迎提交错误报告、代码贡献和派生项目。错误报告和其他讨论请前往
[issues](http://github.com/version-fox/vfox/issues)。

更多信息请参阅 [CONTRIBUTING.md](./CONTRIBUTING.md)。

如需贡献插件，请前往[公共注册表](https://github.com/version-fox/vfox-plugins)。

## 感谢

> 感谢 JetBrains 提供免费开源许可 : )

<a href="https://www.jetbrains.com/?from=gev" target="_blank">
  <img src="https://i.loli.net/2021/02/08/2aejB8rwNmQR7FG.png" width="200" height="200" alt="JetBrains logo" />
</a>

<a href="https://hellogithub.com/repository/a32a1f2ad04a4b8aa4dd3e1b76c880b2" target="_blank"><img src="https://api.hellogithub.com/v1/widgets/recommend.svg?rid=a32a1f2ad04a4b8aa4dd3e1b76c880b2&claim_uid=TV6tBSMzmZUWQqk" alt="Featured｜HelloGitHub" style="width: 250px; height: 54px;" width="250" height="54" /></a>

## COPYRIGHT

[Apache 2.0 license](./LICENSE) - Copyright (C) 2026 Han Li
and [contributors](https://github.com/version-fox/vfox/graphs/contributors)
