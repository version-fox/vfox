# 插件相关命令

插件是`vfox`知道如何处理`Node.js`、`Java`、`Elixir`等不同工具的方式。

请参阅[创建插件](../plugins/create/howto.md)了解用于的支持更多工具的插件API。

## Available

列举[索引仓库](https://github.com/version-fox/vfox-plugins)中所有可用的插件。

**用法**

```shell
vfox available
```

使用 `vfox available --long` 可同时显示索引仓库提供的插件描述。 <Badge type="tip" text=">= 1.1.2" vertical="middle" />

## Add

添加插件,支持安装[仓库插件](../plugins/available.md)和自定义插件。

**用法**

```shell
vfox add <plugin-name> [<plugin-name>...]
vfox add --alias <alias> <plugin-name>
vfox add --source <url-or-path> [--alias <alias>] [<plugin-name>]
vfox add --replace [--source <url-or-path>] [--alias <alias>] [<plugin-name>]
vfox add --link <dir> [<plugin-name>]
```

`plugin-name`: 插件名称， 如`nodejs`。可以同时安装多个插件, 用空格分隔。

插件名一律为小写：名称中的大写字母，无论来自 `plugin-name`、`--alias` 还是插件本身，添加时都会转为小写，例如 `vfox add --alias Node nodejs` 添加的是 `node`。

已添加的插件不能重复添加，除非使用 `--replace` <Badge type="tip" text=">= 1.1.2" vertical="middle" />，或者该插件无法加载（`vfox doctor` 会报告 `plugin.load-failed`）。以相同名称重新添加无法加载的插件会将其替换，并保留已安装的版本和当前选择的版本，而 `vfox remove` 会将它们删除。目录为链接的插件不会被替换。

**选项**

- `--alias`: 设置插件别名。以别名添加的插件是一个独立的 SDK：它的链接和 `PATH` 条目以别名命名，因此可以与以其他名称添加的同一插件同时使用。主运行时链接为 `sdks/<别名>`，插件安装的每个附加运行时链接为 `sdks/<别名>.<附加运行时名称>`。单纯改名也是如此：执行 `vfox add --alias node nodejs` 后，链接是 `sdks/node`，而不是 `sdks/nodejs`。
- `-s, --source`: 从 `.lua` 文件或 `.zip` 压缩包安装插件。请传入本地文件路径（不是 `file://` URL），或使用 HTTP 或 HTTPS URL。扩展名必须是小写。不能直接安装插件目录；要使用目录中的插件，请使用 `--link`；要运行其中的测试，请使用 `vfox plugin test <目录>`。
- `--replace`: 如果插件已添加，则用仓库中的插件或 `--source` 指定的插件替换它；新插件的版本可以更旧、相同或更新。已安装和已链接的版本、当前选择的版本以及版本别名都会保留。如果新插件下载或校验失败，则保留原插件。旧版插件可能无法识别新版插件安装的内容。 <Badge type="tip" text=">= 1.1.2" vertical="middle" />
- `--link`: 通过插件目录中的链接（Windows 上为 junction）直接使用某个目录中的插件。 <Badge type="tip" text=">= 1.1.2" vertical="middle" /> 插件以 `plugin-name` 添加；未提供时使用插件自身的名称。参见[链接插件源码目录](#link-a-plugin-checkout)。

::: warning 注意
`--alias`、`--source` 和 `--replace` 不支持在安装多个插件时使用。同时添加多个插件时，若有任意插件添加失败，命令会返回非零退出码。
:::

**例子**

**安装仓库插件**

```shell
vfox add --alias node nodejs

vfox add golang java nodejs
```

**安装自定义插件**

```shell
vfox add --source https://github.com/version-fox/vfox-nodejs/releases/download/v0.0.5/vfox-nodejs_0.0.5.zip custom-node
```

**换回旧版插件并保留已安装的版本** <Badge type="tip" text=">= 1.1.2" vertical="middle" />

```shell
vfox add --replace --source https://github.com/version-fox/vfox-nodejs/releases/download/v0.0.5/vfox-nodejs_0.0.5.zip nodejs
```

### 链接插件源码目录 <Badge type="tip" text=">= 1.1.2" vertical="middle" /> {#link-a-plugin-checkout}

```shell
vfox add --link ./vfox-nodejs
vfox add --link ./vfox-nodejs node-dev
```

`vfox` 直接从给定的目录读取链接的插件，因此修改会在执行下一条命令时生效。`vfox search` 的结果不会为它缓存，`vfox` 也不会向该目录写入任何内容。

- 插件必须能够加载并支持当前版本的 `vfox`，否则不会创建链接。
- 在 Windows 上，无法链接网络驱动器或共享上的目录。
- 如果已添加同名插件，即使它无法加载，也会被拒绝。请先将其移除。
- `--link` 不能与 `--source`、`--alias` 或 `--replace` 同时使用。
- `vfox remove` 会删除链接和已安装的版本，并保留该目录原样。
- 目录被移动或删除后，插件无法加载，`vfox doctor` 会报告 `plugin.load-failed`。

## Info

查看指定插件信息

**用法**

```shell
vfox info <plugin-name>
vfox info <plugin-name>@<version>
vfox info [options] <plugin-name>
```

`plugin-name`: 插件名称， 如`nodejs`。
`version`: 插件的特定版本，或[安装时使用的名称](./core-commands.md#installed-as)，例如 `stable`。

**选项**

- `-f, --format`: 使用给定的 Go 模板格式化输出。可用字段：
  - 插件信息：`Name`、`Version`、`Homepage`、`InstallPath`、`Description`；`License`、`MinRuntimeVersion`、`LegacyFilenames`、`Notes`、`ShadowHints`、`Hooks` <Badge type="tip" text=">= 1.1.2" vertical="middle" />
  - 版本信息：`Name`、`Version`、`Path`；`Home`、`Origin`、`Target` <Badge type="tip" text=">= 1.1.0" vertical="middle" />
- `--json`: 以 JSON 输出。 <Badge type="tip" text=">= 1.1.0" vertical="middle" /> 对插件，包含 `name`、`version`、`homepage`、`installPath`、`description`，以及 `license`、`minRuntimeVersion`、`legacyFilenames`、`notes`、`shadowHints`（`match`、`message`、`url`）和 `hooks`。 <Badge type="tip" text=">= 1.1.2" vertical="middle" /> 对某个版本，还会包含插件设置的环境变量和 `vfox` 保存的回执。

对插件而言，`Hooks` 列出它实现的可选[钩子](../plugins/create/howto.md)：`PostInstall`、`PreUse`、`ParseLegacyFile`、`PreUninstall`、`Fingerprint`、`Detect`、`Paths` 和 `PostMigrate`。文本输出仅在有值时显示 `License`、`Min vfox`、`Legacy` 和 `Hooks`。 <Badge type="tip" text=">= 1.1.2" vertical="middle" />

对某个版本而言，`Home` 是 SDK 的主运行时目录，也就是应该让 `JAVA_HOME` 之类指向的目录；`Path` 是包含它的那一层（版本目录），保持原有含义不变。`Origin` 是 `installed` 或 `linked`（见 [`vfox link`](./core-commands.md#link)），`Target` 是链接版本所指向的目录。

**例子**

**查看插件信息**

```shell
vfox info nodejs
```

**查看特定版本路径**

```shell
vfox info nodejs@20.0.0
```

**使用模板格式化输出**

```shell
vfox info --format "{{.Homepage}}" nodejs
vfox info --format "{{.InstallPath}}" nodejs
vfox info --format "{{.Path}}" nodejs@20.0.0
vfox info --format "{{.Home}}" nodejs@20.0.0
```

**机器可读的输出** <Badge type="tip" text=">= 1.1.0" vertical="middle" />

```shell
vfox info --json java@17.0.9
```

## Remove

删除本地安装的插件。

**用法**

```shell
vfox remove [options] <plugin-name>
```

**选项**

- `-y, --yes`: 跳过确认提示。

::: danger 注意
删除插件，`vfox`会同步删除当前插件安装的所有版本运行时。
:::

## Update

更新指定的或全部已安装插件版本。

**用法**

```shell
vfox update <plugin-name>
vfox update --all # 更新所有已安装插件
vfox update --check <plugin-name> # 查看是否有新版本
vfox update --check --all # 检查所有已安装插件
```

目录为链接的插件不会被更新：`vfox update --all` 会将其跳过，`vfox update <plugin-name>` 会保留该链接并返回错误。 <Badge type="tip" text=">= 1.1.2" vertical="middle" />

**选项**

- `-a, --all`：更新所有已安装插件。
- `--check` <Badge type="tip" text=">= 1.1.2" vertical="middle" />：显示已安装的版本以及可用的新版本，不下载也不修改任何插件。

```shell
$ vfox update --check --all
alpha     0.1.0    cannot check: no manifest (updateUrl)
dev       0.1.0    skipped: its directory is a link
golang    0.3.0    -> 0.4.0
nodejs    0.5.0    latest
```

无法加载的插件也会列出，版本显示为 `unknown`。如果某个插件查询失败，其他插件仍会继续检查，退出码为 1；否则无论是否有新版本，退出码均为 0。
