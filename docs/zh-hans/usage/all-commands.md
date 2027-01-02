# 所有命令

```shell
vfox - vfox is a tool for runtime version management.
vfox available      List all available plugins
vfox add <plugin-name> [<plugin-name>...]  从插件仓库安装一个或多个插件；任何一个安装失败都会返回非零退出码。
vfox add --alias <alias> <plugin-name>  以别名安装仓库中的一个插件。
vfox add --source <url-or-path> [--alias <alias>] [<plugin-name>]  从 .lua 文件或 .zip 压缩包安装插件。
vfox add --replace [--source <url-or-path>] [--alias <alias>] [<plugin-name>]  替换已添加的插件，并保留已安装的版本。
vfox add --link <dir> [<plugin-name>]  直接使用目录中的插件。
vfox remove <sdk-name>          Remove a plugin
vfox update [<sdk-name> | --all] Update a specified or all plugin(s)
vfox update --check <sdk-name> | --all  查看哪些插件有新版本，不进行更新
vfox info <sdk-name>[@<version>] [options]  显示插件信息或 SDK 路径，支持格式化选项
vfox search [--json] <sdk-name> Search available versions of a SDK
vfox latest <sdk-name>[@<request>]  显示 install 会选择的版本，但不安装
vfox install <sdk-name>@<version> Install the specified version of SDK
vfox uninstall <sdk-name>@<version> Uninstall the specified version of SDK
vfox prune [<sdk-name>...] [--dry-run] [-y]  删除 vfox 所知范围内没有被选用的已安装版本
vfox lock [--json]                  把 .vfox.toml 中各版本的安装来源记录到 vfox.lock
vfox lock --check [--json]          将已安装的版本与 vfox.lock 进行比较
vfox link <sdk-name>@<version> <path>  把本机上已有的 SDK 当作一个版本来用（vfox link --detect <sdk-name> 让插件自己去找）
vfox alias set|list|unset           给已安装的版本起自己的短名字
vfox doctor [<sdk-name>[@<version>]] 检查 vfox 和已安装的 SDK 有没有问题
vfox doctor --report [--json]     打印报告问题所需的环境信息，然后打印检查结果
vfox use [--global --project --session] <sdk-name>[@<version>]...   Use the specified version of SDK for different scope
vfox unuse [--global --project --session] <sdk-name>   Unset the SDK version from the specified scope
vfox exec <sdk-name>[@<version>]... -- <command> [args...]   Execute a command in vfox managed environment
vfox exec <sdk-name>[@<version>] <command> [args...]         Execute a command in vfox managed environment for a single SDK
vfox exec -- <command> [args...]                             Execute a command in vfox managed environment with the configured SDKs
vfox list [--json] [<sdk-name>]     List all installed versions of SDK
vfox current [<sdk-name>]           Show the current version of SDK
vfox include-path <sdk-name>[@<version>]  显示 SDK 版本的 include 目录，由插件报告
vfox lib-path <sdk-name>[@<version>]      显示 SDK 版本的 lib 目录，由插件报告
vfox config [<key>] [<value>]       Setup, view config
vfox migrate <path>                 把 SDK 安装根目录搬到新位置，并设置 storage.sdkPath
vfox cd [--plugin] [<sdk-name>]     Launch a shell in the VFOX_HOME, SDK directory, or plugin directory
vfox upgrade                    Upgrade vfox to the latest version
vfox --version                  显示当前安装的 vfox 版本
vfox -v                         vfox --version 的别名
vfox -V                         vfox --version 的别名
vfox help                      Show this help message
```
