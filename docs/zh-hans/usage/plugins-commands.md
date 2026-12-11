# 插件相关命令

插件是`vfox`知道如何处理`Node.js`、`Java`、`Elixir`等不同工具的方式。

请参阅[创建插件](../plugins/create/howto.md)了解用于的支持更多工具的插件API。

## Available

列举[索引仓库](https://github.com/version-fox/vfox-plugins)中所有可用的插件。

**用法**
```shell
vfox available
```

## Add

添加插件,支持安装[仓库插件](../plugins/available.md)和自定义插件。

**用法**

```shell
vfox add [options] <plugin-name> [<plugin-name2>...]
```
`plugin-name`: 插件名称， 如`nodejs`。可以同时安装多个插件, 用空格分隔。

插件名一律为小写：名称中的大写字母，无论来自 `plugin-name`、`--alias` 还是插件本身，添加时都会转为小写，例如 `vfox add --alias Node nodejs` 添加的是 `node`。

**选项**
- `-a, --alias`: 设置插件别名。以别名添加的插件是一个独立的 SDK：它的链接和 `PATH` 条目以别名命名，因此可以与以其他名称添加的同一插件同时使用。主运行时链接为 `sdks/<别名>`，插件安装的每个附加运行时链接为 `sdks/<别名>.<附加运行时名称>`。单纯改名也是如此：执行 `vfox add --alias node nodejs` 后，链接是 `sdks/node`，而不是 `sdks/nodejs`。
- `-s, --source`: 安装指定路径下的插件（可以是远程文件也可以是本地文件）

::: warning 注意
`--alias` 和 `--source` 不支持在安装多个插件时使用。同时添加多个插件时，若有任意插件添加失败，命令会返回非零退出码。
:::

**例子**

**安装仓库插件**
```shell
$ vfox add --alias node nodejs

$ vfox add golang java nodejs
```


**安装自定义插件**
```shell
$ vfox add --source  https://github.com/version-fox/vfox-nodejs/releases/download/v0.0.5/vfox-nodejs_0.0.5.zip custom-node
```

## Info

查看指定插件信息

**用法**

```shell
vfox info <plugin-name>
vfox info <plugin-name>@<version>
vfox info [options] <plugin-name>
```

`plugin-name`: 插件名称， 如`nodejs`。
`version`: 插件的特定版本。

**选项**

- `-f, --format`: 使用给定的 Go 模板格式化输出。可用字段：
  - 插件信息：`Name`、`Version`、`Homepage`、`InstallPath`、`Description`
  - 版本信息：`Name`、`Version`、`Path`、`Home`、`Origin`、`Target`
- `--json`: 以 JSON 输出。对某个版本，还会包含插件设置的环境变量和 `vfox` 保存的回执。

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

**机器可读的输出**
```shell
vfox info --json java@17.0.9
```

## Remove

删除本地安装的插件。

**用法**

```shell
vfox remove <plugin-name>
```

::: danger 注意
删除插件，`vfox`会同步删除当前插件安装的所有版本运行时。
:::



## Update

更新指定的或全部已安装插件版本。

**用法**

```shell
vfox update <plugin-name>
vfox update --all # 更新所有已安装插件
```

