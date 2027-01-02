# 核心命令

## Search

获取指定 SDK 所有可用的运行时版本。

**用法**

```shell
vfox search [options] <sdk-name> [...optionArgs]
```

`sdk-name`: 运行时名称， 如`nodejs`、`custom-node`。
`optionArgs`: 传给插件 `Available` 钩子的参数，例如 `--no-cache`。是否生效取决于插件。

**选项**

- `--json` <Badge type="tip" text=">= 1.1.2" vertical="middle" />: 以 JSON 输出可用版本，不打开交互式选择器。

在 `--` 之前，`-h`、`-help`、`-debug` 和 `-json` 无论在什么位置都由 vfox 读取。它们也可以写成两个 `-`，或者带值，例如 `--debug=false` 或 `--json=false`。第一个其他参数是 SDK 名称。除了 `-h`、`-help`、`-debug` 和 `-json`，SDK 名称之后的参数都会传给插件，包括 `-v` 和 `--version`。`--` 之后的参数都会传给插件，但如果 SDK 名称在 `--` 之后，它仍然是 SDK 名称。SDK 名称不能以 `-` 开头。

```shell
vfox search clang --no-cache
vfox search clang -- --help   # --help 传给插件
vfox search -- clang --help   # clang 是 SDK 名称，--help 传给插件
```

使用 `--json` 时，会按插件返回的顺序输出可用版本，没有备注时 `note` 为 `null`：

```json
{
  "sdks": [
    {
      "sdk": "nodejs",
      "versions": [
        {
          "version": "22.11.0",
          "note": "LTS",
          "additions": [{"name": "npm", "version": "10.9.0"}],
          "installed": false
        },
        {
          "version": "20.18.0",
          "note": null,
          "additions": [],
          "installed": true
        }
      ]
    }
  ]
}
```

插件未返回任何版本时，`"versions"` 为 `[]`，退出状态为 `0`。`--json` 不会询问是否添加未安装的插件；插件不存在或查询失败时退出状态为 `1`，标准输出为空。

::: warning 缓存

`vfox`会缓存`search`的非空结果，默认缓存时间为`12h`。空结果不缓存，下一次 `search` 会再次调用插件。带插件参数的 `search` 也不使用缓存，每次都会调用插件。如果插件通过 `--no-cache` 等参数刷新列表，也应删除插件目录下的 `.available.cache`，这样之后不带参数的 `search` 也能得到新结果。

如果你想禁用，可以通过`vfox config`命令进行配置。

```shell
vfox config cache.availableHookDuration 0
```

其余操作, 请查看[配置#缓存](../guides/configuration.md#%E7%BC%93%E5%AD%98)。

:::

::: tip 快捷安装
选择目标版本， 回车即可快速安装。
:::

::: tip 自动安装
如果本地没有安装 SDK，`search` 命令会询问是否从远端仓库检索插件并安装到本地；在非交互式终端中不会询问，而是提示先运行 `vfox add <plugin-name>`。
:::

## Latest <Badge type="tip" text=">= 1.1.2" vertical="middle" /> {#latest}

显示 `install` 会选择的版本，但不安装。

**用法**

```shell
vfox latest <sdk-name>[@<request>]
```

`sdk-name`: SDK 名称。需要先添加插件，`latest` 不会添加插件。
`request`: 与 `install` 的写法相同，例如 `22`。省略它或者写成 `latest` 时，显示没有标记为预发布的最新版本。

```shell
$ vfox latest nodejs
24.1.0
$ vfox latest nodejs@22
22.16.0
```

标准输出只有版本号，脚本可以直接使用：

```shell
version=$(vfox latest nodejs@22) && vfox install -y "nodejs@$version"
```

其他内容（例如插件打印的内容）都写到标准错误。没有可用版本或者插件出错时，命令以状态码 1 退出，标准输出为空。

::: tip
省略 `request` 时，版本列表使用[与 `search` 相同的缓存](#search)；指定 `request` 时，每次都会调用插件。如果插件不解析部分版本号，就会原样返回，因此 `vfox latest <sdk-name>@22` 会显示 `22`，也就是 `vfox install <sdk-name>@22` 会尝试安装的版本。与 `install` 一样，不解析[别名](#alias)。
:::

## Install

将指定的 SDK 版本安装到您的计算机并缓存以供将来使用。

**用法**

```shell
vfox install <sdk-name>@<version>

vfox i <sdk-name>@<version>
```

`sdk-name`: SDK 名称

`version`: 需要安装的版本号

**选项**

- `-a, --all`: 安装 .vfox.toml 中记录的所有 SDK 版本。其中尚未添加的插件会连同其注册表清单中的下载地址一起列出；添加插件会运行该插件的代码，因此只会在你确认后添加，确认提示默认为否。如果回答否，`install --all` 会跳过这些插件及其 SDK 并列出插件名称，已添加插件的 SDK 仍会正常安装。使用 `--yes` 时，`install --all` 不会添加这类插件：它会以状态码 1 退出，指出插件名称，并提示先运行 `vfox add <name>`；已添加插件的 SDK 仍会正常安装。未使用 `--yes` 且处于非交互环境时，无论是否有插件会被添加，`install --all` 都会像以前一样拒绝，并提示使用 `--yes`。工具的[属性](../guides/quick-start.md#tool-attributes)会传给它的插件；由项目配置提供版本的 `vfox install <sdk-name>` 也是如此。 <Badge type="tip" text=">= 1.1.2" vertical="middle" />
- `-y, --yes`: 直接安装，跳过确认提示。`install --all` 不会添加仅由 `.vfox.toml` 指定的插件；请先对每个插件运行 `vfox add <name>`。
- `-u, --use` <Badge type="tip" text=">= 1.1.0" vertical="middle" />: 安装完成后在当前 shell 会话中使用该版本，等同于 `vfox use`，因此同样需要已激活的 shell（`vfox activate`）。不能与 `--all` 同时使用，必须指定版本（不会进入选择器），每个 SDK 只能指定一个版本。
- `--reinstall` <Badge type="tip" text=">= 1.1.0" vertical="middle" />: 用全新的副本替换已安装的版本，例如 SDK 在原地改动过自己之后（见 [Doctor](#doctor)）。版本号需与已安装的完全一致。通过 [`vfox link`](#link) 登记的版本不能重装。用 `--as` 做出的副本会按它当初请求的版本、以原来的名字重装，而且只有当该请求仍解析到它当初安装的版本时才会重装。插件会收到该版本安装时使用的[属性](../guides/quick-start.md#tool-attributes)。如果重装失败，已安装的版本保持原样；如果重装被中断（例如按下 Ctrl-C），下一次对该版本执行 `vfox install` 或 `vfox uninstall` 时会先把它恢复。重装完成之前，两份副本会同时占用磁盘空间。<Badge type="tip" text=">= 1.1.2" vertical="middle" />
- `--as <name>` <Badge type="tip" text=">= 1.1.1" vertical="middle" />: 把该版本安装为同一版本的第二份副本，并使用这个名字，这样同一个版本可以安装多次。名字不能只由数字和点组成（例如 `3.12`、`3.12.7`），因为那会被当作版本号；也不能是该 SDK 的[别名](#alias)。不能与 `--all`、`--reinstall` 或 `--locked` 同时使用，且只能指定一个版本。下方的“命名副本”说明了具体用法。
- `--locked` <Badge type="tip" text=">= 1.1.2" vertical="middle" />: 仅安装当前目录 `vfox.lock` 为本平台记录的版本，并在解压及执行 `PostInstall` 之前按锁定校验和校验每次下载。只读取当前目录的 `.vfox.toml`（或 `vfox.toml`）和 `vfox.lock`，从不写入 `vfox.lock`。在任何下载开始之前，如果缺少或无法读取锁文件、缺少工具或平台条目、版本不一致、同时使用 `--as`、手动输入了与锁定版本不同的版本号，或指定的工具仅存在于全局/会话作用域中，都会直接失败。`system` 和链接版本会附带提示跳过。已安装的版本会像 `vfox lock --check` 一样比对回执；如果有差异或缺少回执，会以状态码 1 退出并提示运行 `vfox install --reinstall --locked`。不比较 URL，因此镜像地址可继续使用。没有锁定校验和的来源会输出提示，并且仍受 `security.requireChecksum` 约束。

::: tip 命名副本 <Badge type="tip" text=">= 1.1.1" vertical="middle" />
`--as` 用于在已有某个版本的情况下再安装一份，例如一份 Python 3.12 用于 CUDA 开发，另一份用于数据库开发：

```shell
vfox install python@3.12
vfox install python@3.12 --as 3.12-db
vfox use python@3.12-db
```

`python@3.12` 仍然指原来的安装，`vfox list python` 会把副本显示在它所复制的版本旁边，形如 `3.12-db (3.12.7)`。 <Badge type="tip" text=">= 1.1.1" vertical="middle" /> 副本按自己的名字使用、列出、设置别名和卸载，卸载副本不会影响它所复制的版本。名字的规则与 [`vfox link`](#link) 相同，但不能只由数字和点组成，也不能是该 SDK 的[别名](#alias)，并且不能已经被安装或链接。卸载正在使用的版本时，`vfox` 会切换到另一个版本的安装；只有在没有其他安装时才会切换到副本。

名字只在创建它的那台机器上存在，因此使用了该名字的 `.vfox.toml`，在每台机器上都需要执行相同的 `vfox install ... --as`。
:::

::: tip 自动安装
你可以一次性安装多个 SDK，通过空格分隔。

```shell
vfox install nodejs@20 golang ...
```

:::

::: tip
直接安装，跳过确认提示

```shell
vfox install --yes nodejs@20
vfox install --yes --all
```

配合 `--all` 使用时，`--yes` 仍会拒绝添加尚未添加的插件；请先对它们运行 `vfox add <name>`。

:::

## Use

设置运行时版本

**用法**

```shell
vfox use [options] <sdk-name>[@<version>]...

vfox u [options] <sdk-name>[@<version>]...
```

`sdk-name`: SDK 名称

`version`[可选]: 使用 指定版本运行时。如不传， 则下拉选择。

多个 SDK <Badge type="tip" text=">= 1.1.2" vertical="middle" />：`use` 可以接受一个列表，按顺序在同一个作用域中选择每个 SDK。其中一个失败时，其余的仍会生效，命令会列出失败的项并以状态码 1 退出。使用列表时不会询问版本：未指定版本的 SDK 使用项目的 `.vfox.toml`、`vfox.toml` 或 `.tool-versions` 中的版本，如果没有则失败。这里不会读取 `.nvmrc` 等旧版本文件。同一个 SDK 的两个版本会在做任何更改之前被拒绝。如果一个未指定版本的名称后面跟着另一个未指定版本、也不是已添加插件的名称，例如 `vfox use nodejs lts` 中的 `lts`，同样会被拒绝：它很可能是版本，应写作 `nodejs@lts`。

**选项**

- `-g, --global`: 全局生效
- `-p, --project`: 当前目录下生效
- `-s, --session`: 当前 Shell 会话内生效

::: tip 默认作用域
默认`Session`作用域。

它需要已激活的 shell（`vfox activate`）。在未激活的 shell 中，`use` 在 `Unix-like` 系统上无论指定哪个作用域都会拒绝执行，在 `Windows` 上会给出警告并切换到 `Global` 作用域。
:::

版本 `system` 让该 SDK 在这个作用域中不由 vfox 管理，与 asdf 和 mise 相同：`vfox env` 不会把该 SDK 的任何目录放到 `PATH` 上，也不会退回到更低的作用域，shell 因此使用 vfox 之外 `PATH` 上的版本。这个名字下没有安装任何东西，所以 `vfox use` 直接把它写入该作用域，不检查是否已安装，不创建链接，并删除该作用域之前所选版本的链接。`.vfox.toml` 中的 `<sdk> = "system"` 和 `.tool-versions` 中的 `<sdk> system` 效果相同。[`vfox unuse`](#unuse) 会删除它，下一级作用域重新生效。配置的版本是 `system` 时，`vfox exec` 运行命令时同样不会把该 SDK 的任何目录放到 `PATH` 上。`vfox install <sdk>@system` 和 `vfox exec <sdk>@system` 会失败；请改用 `vfox use <sdk>@system` 选择它。 <Badge type="tip" text=">= 1.1.2" vertical="middle" />

```shell
vfox use -g nodejs@20.0.0
vfox use -p nodejs@20.0.0 golang@1.23.0   # 在当前目录中选择两个 SDK
vfox use -s nodejs@system   # 当前 shell 使用 vfox 之外 PATH 上的 nodejs
```

### 安装时使用的名称 <Badge type="tip" text=">= 1.1.2" vertical="middle" /> {#installed-as}

插件可以把 `stable`、`lts` 这样的名称解析为某个发行版：`vfox install flutter@stable` 会以版本号保存该发行版。`use`、`uninstall`、`info`、`include-path` 和 `lib-path` 也接受这个名称：

```shell
vfox install flutter@stable     # 例如安装 3.24.0
vfox use -p flutter@stable      # 把 3.24.0 写入 .vfox.toml
vfox uninstall flutter@stable   # 卸载 3.24.0
```

- 这个名称最后才查找。同名的已安装版本或[别名](#alias)优先。对 `use` 来说，插件为它选择的版本和以它开头的最新版本（`20` 对应 `20.19.0`）也优先；有版本以这个名称安装时，其他命令与 `use` 的选择一致。
- 如果有多个版本以这个名称安装，则使用其中最新的一个。此时 `uninstall` 不会删除任何内容，而是列出这些版本；如果 `use` 会为这个名称选择另一个版本，或者 vfox 无法确定某个版本安装时使用的名称（例如它的安装被中断），也是如此。
- 名称取自创建该版本的那次安装。`stable` 对应的发行版已经安装时，再次安装 `stable` 不会增加任何记录；`install --reinstall` 会把名称替换为你给出的版本号。在 vfox 开始保存回执之前安装的版本，以及用 `install --as` 创建的副本，都不会通过这种方式找到。`latest` 和 `system` 也不会。
- 只查找你在命令行输入的名称。版本文件必须写明版本号。

[`vfox exec`](#exec) 则跟随渠道：它会询问插件 `stable` 现在是哪个发行版，如果没有安装就安装它。因此渠道更新之后，`use` 和 `exec` 可能选择不同的发行版。只有在插件无法给出答案时（例如没有网络），`exec` 才会运行已安装的版本。

## Unuse

从指定作用域取消设置运行时版本

**用法**

```shell
vfox unuse [options] <sdk-name>
```

`sdk-name`: SDK 名称

**选项**

- `-g, --global`: 从全局作用域移除
- `-p, --project`: 从项目作用域移除（当前目录）
- `-s, --session`: 从会话作用域移除（当前 Shell 会话）

::: tip 默认作用域
默认`Session`作用域。

与 `vfox use` 相同，它需要已激活的 shell（`vfox activate`）。在未激活的 shell 中，`unuse` 在 `Unix-like` 系统上会拒绝执行，在 `Windows` 上会给出警告并切换到 `Global` 作用域。`-g` 和 `-p` 不需要激活。
:::

::: warning 效果
使用 `unuse` 后，SDK 将不再在指定作用域中处于活动状态。如果 SDK 在其他作用域中配置，那些将根据 vfox 的作用域层次结构优先生效（Project > Session > Global）。
:::

## Uninstall

卸载指定版本的 SDK。

**用法**

```shell
vfox uninstall <sdk-name>@<version>
vfox un <sdk-name>@<version>
vfox uninstall --skip-installer-cleanup <sdk-name>@<version>
```

`sdk-name`: SDK 名

`version`: 具体版本号。版本号必填：`@` 后面为空的 `vfox uninstall <sdk-name>@` 会被拒绝。也可以使用[安装时使用的名称](#installed-as)，例如 `stable`，前提是它只对应一个已安装的版本。

如果卸载的是全局版本，其余已安装版本中最新的一个会成为全局版本。只有没有其他版本时，才会使用 `install --as` 创建的副本。 <Badge type="tip" text=">= 1.1.1" vertical="middle" /> 插件无法设置的版本会被跳过并给出警告；如果没有任何版本可以接替，则不会删除任何内容。如果它是唯一已安装的版本，则会取消全局版本设置。链接到被卸载版本目录中的版本也不能接替：它会失效，并会给出指明该版本的警告。如果它就是全局版本，则在切换或取消全局版本之前不会删除任何内容。失效版本的条目会保留，并由 [`vfox doctor`](#doctor) 报告。如果该版本的某些文件或指向它的全局链接无法删除，该版本仍视为已卸载，命令会失败并说明剩余的内容，下次卸载该版本时（无论它是否被重新安装过）会删除剩余的部分。

如果 `install --reinstall` 失败且该版本已不存在，`vfox uninstall` 会删除 `vfox` 为重试而保留的回执。 <Badge type="tip" text=">= 1.1.2" vertical="middle" />

如果无法读取全局配置（用户目录下的 `.vfox.toml`；如果 `~/.version-fox` 目录包含 `plugin`、`temp`、`tmp`、`sdks`、`config.yaml`、`projects`、`.vfox.toml`、`vfox.toml` 或 `.tool-versions` 中的任意一项，用户目录就是它，否则是 `~/.vfox`），例如存在语法错误，则不会卸载任何 SDK 的任何版本，因为该文件可能指定了这个版本或链接到它目录中的版本。请修正或删除该文件后重试。

**选项**

- `--skip-installer-cleanup`: 仅用于 Windows。有些 SDK 通过运行官方安装程序来安装，它们的插件会在删除版本之前清理安装程序留下的内容。如果清理失败，例如策略禁止运行 PowerShell 脚本，或者官方卸载程序已损坏，则不会删除任何内容。使用该选项可以跳过清理，直接删除该版本。 <Badge type="tip" text=">= 1.1.2" vertical="middle" />

`--skip-installer-cleanup` 只接受一个版本，并且必须使用 `vfox list` 中显示的准确名称，也可以是用 `install --as` 创建的副本的名称。别名、版本前缀、链接的版本，以及插件[不支持该选项](../plugins/create/howto.md#skip-the-installer-cleanup)的 SDK 都会被拒绝，此时不会更改任何内容。`vfox` 不会自动使用该选项，也不能通过配置或环境变量启用它。执行时会显示警告，指明该版本及其目录：安装程序的注册表项、快捷方式和文件关联可能会残留。

::: tip 通过 link 登记的版本 <Badge type="tip" text=">= 1.1.0" vertical="middle" />
卸载用 [`vfox link`](#link) 登记的版本，只会删除链接，它指向的 SDK 不会被动。
:::

## Prune <Badge type="tip" text=">= 1.1.2" vertical="middle" /> {#prune}

删除已安装的、并且在 `vfox` 所知范围内没有被任何地方选用的版本。

**用法**

```shell
vfox prune [<sdk-name>...] [--dry-run] [-y]
```

`sdk-name`: SDK 名，不传则检查所有 SDK。

**选项**

- `--dry-run`: 显示将会删除哪些版本以及原因，但不删除任何内容；与 `-y` 同时使用时也是如此。
- `-y, --yes`: 不询问，直接删除。

请先使用 `--dry-run` 查看：

```shell
$ vfox prune --dry-run
nodejs  18.20.4  182 MB  installed 2026-03-02  not selected by global, 2 shells, the current directory, 3 known projects
nodejs  20.11.0  190 MB  installed 2026-05-14  not selected by global, 2 shells, the current directory, 3 known projects
Would remove 2 versions (372 MB). Nothing was removed.
```

不带 `--dry-run` 时，`vfox prune` 会显示同样的列表，询问一次，然后像 [`vfox uninstall`](#uninstall) 那样逐个删除这些版本。在非交互式 shell 中需要加上 `-y`：否则不会删除任何内容，并且在有可删除的版本时退出码为 `1`。某个版本无法删除时，其余版本仍会继续删除；命令会指出失败的版本，并以 `1` 退出。如果轮到某个版本时它已经被选用，或者已经被另一个 shell 删除，则会跳过它。

以下版本会被保留：

- 全局作用域、已打开的 shell 的会话、当前目录以及 `vfox` 已知的项目所设置的版本。`vfox env` 会读取的旧版本文件（例如 `.nvmrc`）同样算在内。`20` 这样的部分版本号只保留 `vfox use` 会为它选中的那一个版本。
- [别名](#alias)指向的版本。
- 用 [`vfox link`](#link) 登记的版本，以及有其他版本链接到其目录中的版本。
- 用 `vfox install --as` 创建的副本。
- 没有回执的版本，即由较早的 `vfox` 安装的版本（`vfox doctor --adopt` 可以补写回执）。
- 正在安装的版本。

如果其中某个版本文件无法读取，`vfox prune` 会停止，不删除任何内容。

::: warning 没有被选用不等于没有在使用
只有在项目中执行过 `vfox use -p` 或 `vfox install --all`，`vfox` 才知道这个项目。项目路径保存在用户目录（如果 `~/.version-fox` 目录包含 `plugin`、`temp`、`tmp`、`sdks`、`config.yaml`、`projects`、`.vfox.toml`、`vfox.toml` 或 `.tool-versions` 中的任意一项，就是它，否则是 `~/.vfox`）下的 `projects` 文件中，每行一个。你也可以手动添加项目。

`vfox` 不知道从未执行过这两个命令的项目、只在命令中指定的版本（例如 `vfox exec nodejs@18 -- npm test`），也不知道[共享 `VFOX_HOME`](../guides/multi-user-sharing.md) 的其他用户选用了哪些版本。确认之前请先检查列表。
:::

如果已知项目的目录或版本文件已经不存在，它就不再保留任何版本。`vfox prune` 会列出这些项目，并在删除版本时把它们从已知项目中移除。如果某个项目位于尚未连接的磁盘上，请先连接该磁盘。

## Lock <Badge type="tip" text=">= 1.1.2" vertical="middle" /> {#lock}

把 `.vfox.toml` 中各版本的安装来源记录到 `vfox.lock`：插件、下载 URL 和校验和。

**用法**

```shell
vfox lock [--check] [--json]
```

**选项**

- `--check`: 将已安装的版本与 `vfox.lock` 进行比较，不写入任何内容。
- `--json`: 以 JSON 输出每个工具锁定的内容和已安装的内容。

`.vfox.toml` 只写明版本名。如果发布者之后替换了下载文件，两台机器上同名的版本可能包含不同的文件。`vfox.lock` 会记下锁定时该版本对应的内容。请把它和 `.vfox.toml` 一起提交。

```toml
# Written by `vfox lock`. Commit it next to .vfox.toml, and do not edit it by hand.
version = 1

[[sdk]]
name = "nodejs"
version = "20.11.0"

[[sdk.platform]]
os = "linux"
arch = "amd64"
plugin = "nodejs@0.5.6"

[[sdk.platform.source]]
name = "nodejs"
url = "https://nodejs.org/dist/v20.11.0/node-v20.11.0-linux-x64.tar.gz"
checksum = "sha256:9556262f6cd4c020af027782afba31ca6d1a37e45ac0b56cecd2d5a4daf720e0"
```

`vfox lock` 读取当前目录中的 `.vfox.toml`（或 `vfox.toml`），以及 `vfox install` 为每个版本留下的回执。它不下载任何内容，也不调用插件的钩子。如果某个版本没有安装，或者 `.vfox.toml` 中只写了 `20` 这样的部分版本号，它不会写入任何内容，并以 `1` 退出。

- `[[sdk]]` 是 `.vfox.toml` 中的一个工具。
- `[[sdk.platform]]` 是执行过 `vfox lock` 的一个平台。`plugin` 是在该平台上安装此版本的插件。请在项目使用的每个平台上都执行一次：在 `.vfox.toml` 中的版本改变之前，其他平台的条目会保留。`.vfox.toml` 中已经没有的工具，其条目会被删除。
- `[[sdk.platform.source]]` 是一个下载来源，SDK 本身有一条，插件为它附加的每个包各有一条。`url` 不含凭据和查询参数；来源是本地路径时不写 `url`。插件没有提供校验和时不写 `checksum`。

有些工具没有可记录的来源，`vfox lock` 会给出提示：

- `system` 和用 [`vfox link`](#link) 登记的版本会被跳过，因为它们不是由 `vfox` 安装的。
- 没有回执的版本，或者回执由 `vfox doctor --adopt` 补写的版本，其条目不含来源。`vfox install --reinstall <sdk-name>@<version>` 会重新下载并写入完整的回执。

在这两种情况下，其他机器为同一版本锁定的来源会保留在文件中。

`vfox lock` 处理 `vfox.lock` 时，会在旁边保留一个空文件 `.vfox.lock.held`，避免两次运行互相覆盖。如果运行恰好在此时被强制终止，该文件会留下，下一次运行会在 30 秒后停止并给出它的路径：确认没有 `vfox` 在运行后，删除该文件即可。

**检查**

`vfox lock --check` 在当前平台上将已安装的版本与 `vfox.lock` 进行比较。请在 `vfox install --all` 之后执行，例如在 CI 任务中。它不写入、不下载任何内容，也不调用插件的钩子。

```shell
$ vfox lock --check
nodejs@20.11.0   checksum differs on linux/amd64
                 locked    sha256:9556262f6cd4c020af027782afba31ca6d1a37e45ac0b56cecd2d5a4daf720e0
                 installed sha256:0f3a5e3f6b3c0f1c1d1a7e0a9b1f3e6d5c4b3a29181706f5e4d3c2b1a0998877
Differs from vfox.lock on linux/amd64: 1 of 1 tool.
```

只要有一个工具不一致，退出码就为 `1`，否则为 `0`。每个工具有一个状态，`--json` 以 `status` 输出：

| 状态 | 含义 | 退出码 |
| :--- | :--- | :----- |
| `ok` | 版本、插件和所有校验和都与 `vfox.lock` 一致 | 0 |
| `not-locked` | 没有 `vfox.lock`，或其中没有该工具或当前平台的条目 | 1 |
| `version` | `vfox.lock` 中的版本与 `.vfox.toml` 中的不同 | 1 |
| `not-installed` | 锁定的版本没有安装 | 1 |
| `checksum` | 某个校验和不同，或某个包只存在于 `vfox.lock` 或只存在于已安装的版本中 | 1 |
| `stale` | `vfox.lock` 中有 `.vfox.toml` 已经没有的工具 | 1 |
| `no-receipt` | 至少有一个包无法比较：没有回执，没有锁定的来源，或者两边没有相同类型的校验和 | 0，并给出提示 |
| `plugin` | 校验和相同，但安装它的插件版本不同 | 0，并给出提示 |
| `linked`、`system` | 该版本不是由 `vfox` 安装的，因此没有可比较的内容 | 0，并给出提示 |

如果校验和不同，请先查明原因再接受它：`vfox install --reinstall <sdk-name>@<version>` 会重新下载该版本，`vfox lock` 则会用已安装版本的校验和替换锁定的校验和。URL 不参与比较。

使用 `--json` 时，`vfox lock --check` 输出每个工具两边的内容，`vfox lock` 输出的内容与随后立即执行 `vfox lock --check --json` 的结果相同。如果任务要求不能在没有比较的情况下通过，可以在其中查找 `no-receipt`：

```json
{
  "sdks": [
    {
      "sdk": "nodejs",
      "required": "20.11.0",
      "status": "no-receipt",
      "locked": {
        "version": "20.11.0",
        "plugin": "nodejs@0.5.6",
        "sources": [
          {
            "name": "nodejs",
            "url": "https://nodejs.org/dist/v20.11.0/node-v20.11.0-linux-x64.tar.gz",
            "checksum": "sha256:9556262f6cd4c020af027782afba31ca6d1a37e45ac0b56cecd2d5a4daf720e0"
          }
        ]
      },
      "installed": {
        "version": "20.11.0",
        "sources": []
      }
    }
  ]
}
```

`required` 是 `.vfox.toml` 中的版本，状态为 `stale` 时为 `null`。`locked` 和 `installed` 在没有内容时为 `null`。如果 `vfox lock` 失败，或者无法读取 `vfox.lock`，原因会输出到 stderr，不输出 JSON。

::: warning vfox.lock 不做什么

- 不带 `--locked` 时，`vfox install`、`vfox use` 和 `vfox env` 都不读取 `vfox.lock`，而 `vfox lock --check` 执行时版本已经安装完毕。如需在解压前强制按锁文件校验，请使用 `vfox install --locked` <Badge type="tip" text=">= 1.1.2" vertical="middle" />。
- 它记录插件提供的校验和，无法判断该校验和本身是否正确。
- `plugin` 是插件自己声明的名称和版本，例如 `nodejs@0.5.6`。如果插件的副本被改动过，但名称和版本都没有变，`vfox.lock` 无法区分，因为 `vfox` 不记录插件文件的校验和。
- `--check` 比较的是记录，而不是文件。它不反映安装之后被改动的文件。[`vfox doctor`](#doctor) 会检查其中一部分改动。
- 它不区分使用不同 C 库的 Linux 系统，例如 Debian 和 Alpine。
- 它只涉及当前目录中的 `.vfox.toml` 和 `vfox.toml`，不涉及全局和会话作用域、上级目录，以及只有 `.tool-versions` 的目录。

:::

## List

查看当前已安装的所有 SDK 版本。

**用法**

```shell
vfox list [options] [<sdk-name>]

vfox ls [options] [<sdk-name>]
```

`sdk-name`: SDK 名称， 不传展示所有。

**选项**

- `--json` <Badge type="tip" text=">= 1.1.2" vertical="middle" />: 以 JSON 输出版本，供编辑器和其他工具使用。

用 [`vfox link`](#link) 登记的版本会标注 `(linked → <路径>)`，有 [别名](#alias) 的版本会显示别名： <Badge type="tip" text=">= 1.1.0" vertical="middle" />

```shell
$ vfox list java
-> 17.0.9-tem [alias: j17] <— current
-> 17-system (linked → /usr/lib/jvm/java-17-openjdk-amd64)
```

`<— current` 标注的是 [`vfox current`](#current) 报告的版本，旧版本文件（例如 `.nvmrc`）同样有效。要求的版本没有安装时，不会标注任何版本。

使用 `--json` 时，会按文本输出的顺序列出每个已添加的 SDK 及其已安装的版本，没有可报告的内容时为 `null`： <Badge type="tip" text=">= 1.1.2" vertical="middle" />

```json
{
  "sdks": [
    {
      "sdk": "java",
      "versions": [
        {"version": "17.0.9-tem", "origin": "installed", "target": null, "resolved": null, "aliases": ["j17"]},
        {"version": "17-system", "origin": "linked", "target": "/usr/lib/jvm/java-17-openjdk-amd64", "resolved": null, "aliases": []}
      ]
    }
  ]
}
```

`origin` 是 `installed` 或 `linked`，`target` 是链接的版本所指向的位置。`resolved` 只对用 [`vfox install --as`](#install) <Badge type="tip" text=">= 1.1.1" vertical="middle" /> 创建的副本有值，即该副本所复制的版本。没有安装任何版本的 SDK 的 `versions` 为 `[]`，没有添加任何 SDK 时输出为 `{"sdks": []}`，这两种情况的退出状态都是 `0`。SDK 不存在时会报错，退出状态为 `1`，标准输出为空。JSON 中不包含哪个版本是当前版本，这由 [`vfox current --json`](#current) 报告。

## Link <Badge type="tip" text=">= 1.1.0" vertical="middle" /> {#link}

把本机上已经存在的 SDK 当作 `vfox` 的一个版本来用，比如系统包管理器装的 JDK、IDE 下载的 JDK，或者 CI runner 工具缓存里自带的 JDK。

不会下载，也不会复制。`vfox` 只保存一个指向该目录的链接，SDK 仍然留在原处、仍然归它原来的主人所有：`vfox uninstall` 只会删除链接。

**用法**

```shell
vfox link [options] <sdk-name>@<version> <path>

vfox ln <sdk-name>@<version> <path>

vfox link --detect [-y] <sdk-name>
```

`sdk-name`: SDK 名称。需要已经添加了它的插件。

`version`: 给这个 SDK 起的名字，原样使用，例如 `17.0.9`、`17-system`、`brew`。可以使用字母、数字、`.`、`_`、`+` 和 `-`，不能是 `latest` 或 `system`，也不能是该 SDK 的[别名](#alias)。

`path`: SDK 所在的目录，即包含 `bin` 的那一层。

**选项**

- `-f, --force`: 把已经链接的版本指向另一个目录。`vfox` 自己安装的版本不会被替换。
- `--detect`: 让插件在本机上查找 SDK，并把找到的链接进来。插件需要实现 [`Detect`](../plugins/create/howto.md#detect) hook。如果其他管理器返回了 `current` 这样的链接，vfox 会链接到检测时它所指向的目录。如果希望升级后跟随 `current` 切换版本，请直接把它的路径传给 `vfox link`。 <Badge type="tip" text=">= 1.1.2" vertical="middle" />
- `-y, --yes`: 配合 `--detect` 使用，不再询问，直接链接找到的全部。

**示例**

```shell
vfox link java@17-system /usr/lib/jvm/java-17-openjdk-amd64
vfox use java@17-system

# 已经链接的版本不会再下载
vfox install java@17-system

# 它在哪里？
vfox info --format "{{.Home}}" java@17-system

# 只删除链接，不删除 JDK
vfox uninstall java@17-system
```

::: tip 插件有发言权
`vfox link` 会让插件判断这个目录像不像它的 SDK：插件放进 `PATH` 且位于 SDK 内的目录必须存在且里面有命令；如果没有任何一个目录位于 SDK 内，则 `PATH` 上任一有命令的目录都可以。否则会拒绝链接并说明原因。
:::

## Alias <Badge type="tip" text=">= 1.1.0" vertical="middle" /> {#alias}

给已安装的版本起一个自己的短名字。

**用法**

```shell
vfox alias set <sdk-name> <alias> <version>
vfox alias list [--json] [<sdk-name>]
vfox alias unset <sdk-name> <alias>
```

**选项**

- `--json` <Badge type="tip" text=">= 1.1.2" vertical="middle" />: 用于 `alias list`，以 JSON 输出别名，供编辑器和其他工具使用。

**示例**

```shell
vfox alias set java j17 17.0.9-tem
vfox use java@j17
```

使用 `--json` 时，`vfox alias list` 按文本输出的顺序输出别名，先按 SDK，再按别名：

```json
{
  "aliases": [
    {"sdk": "java", "alias": "j17", "version": "17.0.9-tem"}
  ]
}
```

没有任何别名时，输出为 `{"aliases": []}`，退出状态为 `0`，与文本输出相同。

::: tip 别名只留在你的机器上
别名保存在你的 `config.yaml` 中，只在命令行输入时解析：`use`、`uninstall`、`info`、`exec`、`doctor`、`include-path` 和 `lib-path`。`vfox use -p java@j17` 写进 `.vfox.toml` 的是真实版本，所以没有这个别名的同事也能正常使用这个文件。
:::

已安装的同名版本永远优先于别名，因此 `alias set` 会拒绝这样的名字。`vfox link` 和 `vfox install --as` 也会拒绝这样的名字，避免任何安装无声地遮住别名。卸载一个版本时，指向它的别名会一并删除。

你输入的版本号开头的 `v`（`v20.1.0` 即 `20.1.0`）只有在没有任何已安装版本、也没有任何别名叫这个名字时才会被去掉。所以别名和用 [`vfox link`](#link) 登记的版本都可以以 `v` 开头。

## Doctor <Badge type="tip" text=">= 1.1.0" vertical="middle" /> {#doctor}

检查 `vfox` 和已安装的 SDK 有没有问题。

**用法**

```shell
vfox doctor [options] [<sdk-name>[@<version>]]
```

**选项**

- `--json`: 以 JSON 输出检查结果。
- `--report`: 在检查结果之前打印报告问题所需的环境信息：`vfox` 的版本和路径、操作系统、shell、正在使用的目录和配置文件、`path.mode`、已添加的插件、当前版本以及 `PATH`。用户主目录显示为 `~`；对于代理、插件仓库和 GitHub 镜像，只显示是否已设置。`PATH` 和目录名可能包含隐私内容，粘贴到 issue 之前请先检查输出。与 `--json` 一起使用时，这些信息位于 `environment` 中；SDK 无法检查时也是如此，此时原因位于 `error` 中。不能与 `--adopt` 同时使用。 <Badge type="tip" text=">= 1.1.2" vertical="middle" />
- `--ignore <finding-id>[:<sdk>[@<version>]]` <Badge type="tip" text=">= 1.1.1" vertical="middle" />: 仅在本次运行中忽略某个结果，与 [`diagnostics.ignore`](../guides/configuration.md#诊断设置) 同时生效，可重复使用。不在已激活的 shell 中运行 `vfox` 的程序可以使用 `vfox doctor --json --ignore path.not-activated`。
- `--adopt`: 为 `vfox` 开始保存回执之前安装的版本补写回执，以它们当前的状态作为之后比较的基准。

`vfox` 会在每个它安装或链接的版本目录里写一个很小的回执（`.vfox-receipt.json`），记录这个版本从哪里来，以及安装时使用的[属性](../guides/quick-start.md#tool-attributes) <Badge type="tip" text=">= 1.1.2" vertical="middle" />；如果插件实现了 [`Fingerprint`](../plugins/create/howto.md#fingerprint)，还会记录能标识这个版本的事实。

| 检查项                    | 级别  | 含义                                                                                                              |
| :------------------------ | :---- | :---------------------------------------------------------------------------------------------------------------- |
| `path.shadowed`           | warn（位于 `path.preserve` 中，或属于已激活的 virtualenv 或 conda 目录时为 info） | SDK 的某个命令没有被运行，因为 `PATH` 中更靠前的位置有同名的可执行文件（pnpm 装的 `node`、系统 JDK……）                |
| `path.not-activated`      | error（Windows 上为 warn） | 当前 shell 没有设置 `vfox activate`                                                                               |
| `path.unusable` <Badge type="tip" text=">= 1.1.1" vertical="middle" /> | error（无法确定 `vfox` 可执行文件的路径时为 warn） | `vfox` 需要的目录（`~/.vfox/tmp`、`~/.vfox/sdks` 或当前工作目录）无法使用或创建                                   |
| `scope.shadowed` <Badge type="tip" text=">= 1.1.2" vertical="middle" /> | warn  | `vfox use` 刚选中的版本在当前目录中并不生效，因为更近的作用域选择了另一个版本（项目 > 会话 > 全局）。只有 `vfox use` 和 `vfox install --use` 会打印它，`vfox doctor` 不会 |
| `sdk.drift`               | warn（链接版本为 info） | SDK 在安装之后被就地改动过（例如 `flutter upgrade`）。处理：`vfox install --reinstall <sdk>@<version>`               |
| `sdk.fingerprint-failed`  | warn  | 插件的 `Fingerprint` 钩子执行失败，无法把该版本与安装时记录的事实比较（见 `sdk.drift`） |
| `sdk.link-dangling`       | error | 链接版本指向的目录不见了                                                                                          |
| `sdk.payload-empty`       | error（目录存在但里面没有命令时为 warn） | 位于 SDK 内、插件放进 `PATH` 的目录不存在或里面没有命令；你自己添加的目录（如 GOPATH 的 `bin`）只在没有目录位于 SDK 内时才算                                                                      |
| `sdk.envkeys-failed`      | error | 插件说不出该往环境里放什么                                                                                        |
| `sdk.legacy-parse-failed` <Badge type="tip" text=">= 1.1.2" vertical="middle" /> | warn  | 插件无法解析项目中的旧版版本文件（例如 `.nvmrc`），或该文件不是普通文件。消息中会给出文件名和报错的第一行；运行 `vfox --debug doctor` 可查看完整的插件报错。 |
| `config.unreadable` <Badge type="tip" text=">= 1.1.2" vertical="middle" /> | error | 全局、会话或项目作用域中的版本文件（`.vfox.toml`、`vfox.toml` 或 `.tool-versions`）无法读取或解析。每个无法读取的文件都会列出其作用域、绝对路径和原因。在 `diagnostics.ignore` 或 `--ignore` 中只能使用不带 SDK 后缀的 ID 忽略。 |
| `sdk.install-interrupted` | warn  | 有一次安装被中断了                                                                                                |
| `sdk.not-installed` <Badge type="tip" text=">= 1.1.2" vertical="middle" /> | warn  | 项目（`.vfox.toml` 或旧版本文件）、会话或全局设置最先要求的版本没有安装，`vfox env` 因此退回到别的版本或不使用任何版本。处理：`vfox install <sdk>@<version>`；如果工具在 `.vfox.toml` 中有[属性](../guides/quick-start.md#tool-attributes)，则用 `vfox install --all`，因为直接输入的版本不会得到这些属性。`vfox env` 按原样匹配版本，而安装会把 `latest` 和 `22` 这样的不完整版本解析为完整版本，并去掉 `v1.0.0` 的 `v`（`vendor` 这样的名字不受影响），因此这些情况下版本文件需写出安装得到的版本；若该版本已安装，则不再建议安装。安装时被改名的版本（如 `21.0.5-tem` 安装为 `21.0.5+11-tem`）同样如此，doctor 通过回执找到它。`8.10` 这样的版本可能本身就是一个发行版，因此仍建议安装，并把已安装的 `8.10.2` 作为另一种选择。与 `vfox use` 一样，不考虑 `vfox install --as` 生成的副本。磁盘上已损坏的版本（如悬空链接）只由其自身的检查项报告。不是有效版本名的版本（如版本范围，或含有 `;`、`$(`、换行或转义序列的版本）只在消息中加引号显示，不给出处理命令，因为项目文件可能来自任何人。doctor 匹配版本时不运行插件的 `PreUse` 钩子。`system` 不会被报告，因为 vfox 不为它安装任何东西 |
| `sdk.dependency-unselected` <Badge type="tip" text=">= 1.1.2" vertical="middle" /> | warn | 正在使用的 SDK 的插件声明了它[依赖](../plugins/create/howto.md#depends)另一个 SDK，但没有任何地方选择后者的版本，或没有添加后者的插件。处理：先 `vfox install <sdk>@<version>`，再 `vfox use <sdk>@<version>` |
| `sdk.no-receipt`          | info  | 安装于回执出现之前，无法发现它被改动过（`vfox doctor --adopt`）                                                   |
| `sdk.unverified` <Badge type="tip" text=">= 1.1.2" vertical="middle" /> | info  | 安装时未对带有 `url` 的来源校验校验和                                                                             |
| `sdk.plugin-missing`      | warn  | 有已安装的版本，但没有添加对应的插件                                                                              |
| `plugin.incompatible`     | warn  | 插件需要更新版本的 `vfox`                                                                                         |
| `plugin.load-failed` <Badge type="tip" text=">= 1.1.2" vertical="middle" /> | error | 已添加插件，但插件无法加载，`vfox` 因此略过这个 SDK                                                               |
| `alias.dangling`          | warn  | 别名指向一个没有安装的版本                                                                                        |

`path.shadowed` 检查的是你的 shell 正在使用的版本，也就是 `vfox env` 放进 `PATH` 的那个：项目、会话和全局设置所要求的版本里，第一个已安装的。指定版本（例如 `vfox doctor java@17`）则改为检查那个版本。如果那个命令其实就是 SDK 自己提供的同一个文件（例如指向 [`vfox link`](#link) 登记的安装的符号链接），就不算遮蔽。

发现未被忽略的错误，或指定的版本没有安装时，退出码为 `1`。

执行 `vfox use` 之后，`vfox` 会自动对刚选中的版本运行快速检查并打印警告。 <Badge type="tip" text=">= 1.1.0" vertical="middle" /> 如何关闭它，或只静音个别结果，见 [诊断设置](../guides/configuration.md#诊断设置)。

## Current

查看当前 SDK 的版本。

**用法**

```shell
vfox current [options] [<sdk-name>]
vfox c
```

**选项**

- `--json` <Badge type="tip" text=">= 1.1.1" vertical="middle" />: 以 JSON 输出版本，供编辑器和其他工具使用。
- `--long` <Badge type="tip" text=">= 1.1.2" vertical="middle" />: 显示选择每个版本的作用域和文件。

SDK 的当前版本是项目、会话和全局配置中最先要求的版本（项目优先），前提是该版本已安装。对于 `.vfox.toml` 没有指定的 SDK，项目中的旧版本文件（例如 `.nvmrc`）同样有效，与 `vfox env` 一致。 <Badge type="tip" text=">= 1.1.1" vertical="middle" /> 只有名称完全一致的版本才算已安装：只安装了 `1.0.0` 时，`"1"` 不算已安装。空白版本（为空或只有空格）不配置任何版本，由下一级作用域决定。无法读取的版本文件同样不配置任何版本。

早期版本的 `vfox current` 不读取旧版本文件，并且遇到空白版本就会停止，因此以下三种情况有所变化： <Badge type="tip" text=">= 1.1.1" vertical="middle" />

- 旧版本文件要求的版本已安装时，现在该版本就是当前版本，而以前 `vfox current` 显示的是全局版本。
- 旧版本文件要求的版本未安装时，现在显示 `N/A` 及该版本，而以前 `vfox current` 显示的是全局版本。
- 空白版本位于已配置的版本之上时，现在会转而使用该已配置的版本，而以前 `vfox current` 显示的是 `N/A`：该版本已安装时，它就是当前版本；未安装时，`vfox current` 显示 `N/A` 及该版本和它的作用域，例如 `alpha -> N/A (2.0.0 in global scope, not installed)`。

要求的版本没有安装时，`vfox current` 会显示该版本及其作用域： <Badge type="tip" text=">= 1.1.1" vertical="middle" />

```shell
$ vfox current
ninja -> N/A (1.11.1 in project scope, not installed)
$ vfox current ninja
no current version of ninja (1.11.1 in project scope, not installed)
```

使用 `--long` 时，每个版本后面会显示它的作用域和需要编辑的文件：

```shell
$ vfox current --long
golang -> 1.23.0 (global, /home/user/.vfox/.vfox.toml)
java -> N/A (21 in project scope, not installed, /home/user/app/.vfox.toml)
nodejs -> 22.1.0 (project, /home/user/app/.nvmrc)
ruby -> N/A
```

使用 `--json` 时，会列出每个已添加的 SDK，没有可报告的内容时为 `null`： <Badge type="tip" text=">= 1.1.1" vertical="middle" />

```json
{
  "sdks": [
    {"sdk": "ninja", "required": "1.11.1", "scope": "project", "source": "/home/user/app/.vfox.toml", "installed": false, "active": "1.12.1"}
  ]
}
```

`required` 是最先要求的版本，`scope` 是它所在的作用域（`project`、`session` 或 `global`）。`source` <Badge type="tip" text=">= 1.1.2" vertical="middle" /> 是设置该版本的文件的绝对路径：`.vfox.toml`、`vfox.toml`、旧版本文件（例如 `.nvmrc`），或尚未迁移到 `.vfox.toml` 的 `.tool-versions`。`installed` 表示 `required` 是否已安装，`active` 是 `vfox env` 放到 `PATH` 中的版本，即所要求的版本中第一个已安装的版本。没有添加任何 SDK 时，输出为 `{"sdks": []}`。

最先要求的版本是 `system` 时，`vfox current` 显示 `system`，使用 `--json` 时报告 `"required": "system"`、`"installed": false` 和 `"active": null`；这算作有当前版本。 <Badge type="tip" text=">= 1.1.2" vertical="middle" />

指定的 SDK 没有当前版本时，退出状态为 `1`，无论是否使用 `--json`。列出所有 SDK 时退出状态为 `0`，版本文件无法读取时也是如此。

## Env

输出当前使用的 SDK 的环境变量。`vfox activate` 会让 shell 自动调用它，通常不需要手动运行。

**用法**

```shell
vfox env --json
```

**选项**

- `--json`: 以 JSON 输出环境，供编辑器和其他工具使用：`paths` 列出 SDK 放到 `PATH` 中的目录，`sdks` 列出每个 SDK 的环境变量。

对每个 SDK，`vfox env` 使用项目、会话和全局配置所要求的版本中第一个已安装的版本，项目优先。对于 `.vfox.toml` 没有指定的 SDK，项目中的旧版本文件（例如 `.nvmrc`）同样有效。配置了但未安装的版本会被跳过，改用下一个。使用 `--json` 时，每个路径都位于其版本的安装目录内，例如该目录下的 `bin`。

## Include 与 lib 路径 <Badge type="tip" text=">= 1.1.1" vertical="middle" /> {#include-与-lib-路径}

打印已安装 SDK 版本的 `include` 或 `lib` 目录，内容由插件报告。编译工具可以直接使用输出：标准输出只有这一个路径，插件或 `--debug` 打印的内容写到标准错误。

**用法**

```shell
vfox include-path <sdk-name>[@<version>]
vfox lib-path <sdk-name>[@<version>]
```

不带 `@<version>` 时，使用当前目录下 `vfox env` 放进 PATH 的版本，即优先级最高且已安装的那个。当前目录没有已安装的版本、指定的版本未安装、插件没有报告该目录，或目录不存在时，命令会失败。插件如何报告这些目录，见 [Paths](../plugins/create/howto.md#paths)。

在 [`vfox exec`](#exec) 运行的命令里（例如 `vfox exec python@3.12.3 -- make`），`exec` 指定的 SDK 使用它选定的版本，而不是配置的版本；该命令再运行的 `exec` 里，没有被它指定的这些 SDK 也一样。该命令启动的 shell 再次激活 `vfox` 之后，这一点不再适用。 <Badge type="tip" text=">= 1.1.1" vertical="middle" />

```shell
include_dir=$(vfox include-path python) &&
  lib_dir=$(vfox lib-path python) &&
  cc app.c -I"$include_dir" -L"$lib_dir" -o app
```

## Cd

在 `VFOX_HOME` 或 SDK 目录下启动 shell。

**用法**

```shell
vfox cd [options] [<sdk-name>]
```

`sdk-name`: SDK 名称, 不传默认为 `VFOX_HOME`。

指定 SDK 名称时，shell 会在 [`vfox current`](#current) 报告的版本的目录下启动。如果旧版本文件（例如 `.nvmrc`）要求的版本没有安装，`vfox cd` 会打开 `vfox env` 所回退到的已安装版本，并在 stderr 上说明。如果文件中写的是 `system`（它没有对应的目录），则会打开会话或全局设置所选的版本，并给出同样的说明。

**选项**

- `-p, --plugin`: 在插件目录下启动 shell。

## Migrate <Badge type="tip" text=">= 1.1.1" vertical="middle" /> {#migrate}

把当前安装根目录里的 SDK 搬到一个新目录，并把该目录记为 `storage.sdkPath`。

**用法**

```shell
vfox migrate <path>
```

`path`：新的安装根目录。目录不存在时 `vfox` 会创建它。

当前安装根目录在设置了 `storage.sdkPath` 时就是该路径，否则是 `$VFOX_HOME/cache`。`vfox migrate` 只搬移由 `vfox` 管理的 SDK 目录（包含 `v-*` 版本目录或 `vfox` 安装元数据/锁文件的目录），如果根目录中存在其他文件或目录则会拒绝执行；在有 SDK 安装锁被持有时也会拒绝执行。插件、`config.yaml` 和 `sdks` 链接目录留在原地。

`vfox migrate` 只会改指全局作用域（`sdks`）、当前执行命令所在项目的 `.vfox/sdks` 以及你的 vfox 主目录下 tmp 目录（例如 `~/.vfox/tmp`）中会话目录里的目录链接；当 `__VFOX_CURTMPPATH` 指向的当前会话目录不在该 tmp 目录中时，也会改指该目录中的目录链接；同时重写已搬移 SDK 内部指向旧根目录的绝对符号链接。其他项目中的链接不会被改指；请在其他项目中重新运行 `vfox use` 以重新链接。旧根目录会留下一个标记文件（`.vfox-migrated`），其中记录了它被搬移到的安装根目录。根目录可能被多次搬移，因此这些标记构成一条链，vfox 会沿着这条链找到链的末端。仍解析被搬移根目录的 vfox 命令（即在迁移前读取过配置的那个，或 `storage.sdkPath` 指向被搬移根目录的配置）会拒绝在那里安装、卸载或链接，并说明 `storage.sdkPath` 指向哪个根目录、必须改为指向链末端的最终根目录。用 [`vfox link`](#link) 登记的版本仍然是指向原来那个目录的链接。

`vfox migrate <path>` 会把当前的安装根目录搬过去，并设置 `storage.sdkPath`。`vfox config storage.sdkPath` 只修改这项配置。

迁移进行期间，`vfox` 会在旧根目录写入记录目标路径的 `.vfox-migrating-to`（同时在目标目录写入 `.vfox-migrating`），并在迁移完成或干净回滚后删除这两个标记文件。如果迁移在完成前被中断（例如收到 `SIGKILL` 被强制终止），`.vfox-migrating-to` 会留在旧根目录中。只要该文件存在，`vfox` 就会拒绝 `install`（包括 `--reinstall` 和 `--as`）、`link`、`doctor --adopt` 以及迁移到其他目标路径的 `migrate`，避免新条目写入处于半迁移状态的根目录或遗漏已搬移的 SDK；对于安装目录已经搬移到目标目录的 SDK，在迁移完成前也会拒绝 `vfox remove`。与此同时，`vfox use`、`vfox uninstall` 以及对仍在旧根目录中的 SDK 执行 `vfox remove` 仍然允许，以便你继续使用旧根目录里的 SDK 或移除冲突条目。重新使用记录的目标路径运行 `vfox migrate <path>` 即可继续并完成迁移；如果目标目录已经不存在且旧根目录仍然完整，可以删除旧根目录中的 `.vfox-migrating-to` 以放弃这次迁移。

当 `VFOX_HOME` 指向的目录不是你自己的用户 vfox 主目录（`~/.vfox` 或 `~/.version-fox`），且你自己的 `config.yaml` 没有设置 `storage.sdkPath` 时，`vfox migrate` 会拒绝执行，因为它只更新你的用户 `config.yaml`，不会更新 `$VFOX_HOME/config.yaml`。请手动搬移该安装根目录，并在 `$VFOX_HOME/config.yaml` 中设置 `storage.sdkPath`。

<Badge type="tip" text=">= 1.1.2" />

搬移和配置提交完成后，vfox 会为已搬移的版本调用可选的 [`PostMigrate`](../plugins/create/howto.md#postmigrate) 钩子，修复文件内保存的路径。链接版本会跳过。钩子失败时会显示警告和重装命令，不会回滚搬移，其余版本仍会继续修复。如果配置提交后钩子被中断，请重新安装该版本。若钩子成功但无法刷新回执，vfox 会单独警告，不会建议重装。

## Upgrade

升级 `vfox` 到最新版本。

在 Linux 和 macOS 上，升级会直接替换 `vfox` 可执行文件，因此需要对其所在目录有写权限。如果 `vfox` 安装在 `/usr/local/bin` 等系统目录，请使用 `sudo` 运行，例如 `sudo /usr/local/bin/vfox upgrade`。

**用法**

```shell
vfox upgrade
```

在替换任何文件之前，`vfox upgrade` 会将归档文件的 SHA-256 与该版本的 `checksums.txt` 进行比对。 <Badge type="tip" text=">= 1.1.2" vertical="middle" /> 如果 `PATH` 中有 2.4.2 或更高版本的 [cosign](https://docs.sigstore.dev/cosign/system_config/installation/)，它还会检查该 `checksums.txt` 是否由 vfox 的发布工作流签名，检查失败则停止升级。更旧的 cosign 无法读取该签名，同样会使升级停止。如果没有 cosign，vfox 会提示签名未经检查。cosign 可能需要访问 Sigstore 的网络，并且不会使用 vfox 配置中的代理。 <Badge type="tip" text=">= 1.1.2" vertical="middle" />

从 v1.0.10 起，每个版本都带有签名文件 `checksums.txt.sigstore.json`，缺少该文件时会拒绝升级。 <Badge type="tip" text=">= 1.1.2" vertical="middle" /> `vfox upgrade` 也会拒绝 v1.0.8 及更早的版本，因为它们没有这种签名。如需手动检查下载的文件，请参见[检查下载的文件](../guides/quick-start.md#check-download)。

<Badge type="tip" text=">= 1.1.2" vertical="middle" /> 当最新版本比当前运行的版本更旧时（例如配置的镜像同步滞后），`vfox upgrade` 会保持 `vfox` 不变并给出提示，而不会安装更旧的版本。v1.1.1 仍会安装旧版本。

## Exec <Badge type="tip" text=">= 1.0.0" vertical="middle" /> {#exec}

在 vfox 管理的环境中执行命令。

**用法**

```shell
vfox exec <sdk-name>[@<version>]... -- <command> [args...]

vfox exec <sdk-name>[@<version>] <command> [args...]

vfox exec -- <command> [args...]

vfox x <sdk-name>[@<version>]... -- <command> [args...]

vfox x <sdk-name>[@<version>] <command> [args...]

vfox x -- <command> [args...]
```

`sdk-name`: SDK 名称

`version`[可选]: 指定使用的版本。如不传，则使用当前作用域配置的版本。

只指定单个 SDK 且 `<command>` 及其参数中不包含 `--` 时可以省略 `--`，跟在 `<command>` 之后的标志（如 `--version`、`--help`）会直接透传给 `<command>`。`exec` 自身的前置标志（`--help`/`-h`/`-help` 与 `--debug`/`-debug`）必须放在 `<sdk-name>` 之前（`--debug`/`-debug` 也可放在 SDK 与 `<command>` 或 `--` 之间）；`-v`、`-V` 和 `--version` 属于根命令选项，如需查看 `vfox` 版本请运行 `vfox --version`。但无论是带 `--` 还是不带 `--` 的调用，末尾用于 Shell 补全探测的 `--generate-shell-completion` 都会由 `vfox` 拦截并返回空输出，不会运行 `<command>`；使用 `--` 的形式也不再将该探测参数交给目标命令响应。如果目标工具自身需要接收 `--generate-shell-completion` 参数，可通过 Shell 包装调用，例如：`vfox exec <sdk> sh -c '<tool> --generate-shell-completion'`。

第一个 `--` 始终作为 SDK 列表与 `<command>` 之间的分隔符，其前方的所有参数都会按 SDK 解析。同时指定多个 SDK 时必须使用 `--` 分隔；如果 `<command>` 自身需要接收 `--`，请将 `--` 放在 `<command>` 之前（例如 `vfox exec nodejs@24.14.0 -- npm run build -- --watch`）。 <Badge type="tip" text=">= 1.0.7" vertical="middle" /> 多个 SDK 会按从左到右的顺序合并；如果 PATH 或环境变量发生重叠，左边的 SDK 优先级更高。在 `exec` 运行的命令里再次运行 `exec` 时，第一个 `exec` 指定而第二个没有指定的 SDK 仍然留在 `PATH` 中，排在第二个指定的 SDK 之后。 <Badge type="tip" text=">= 1.1.1" vertical="middle" />

不指定 SDK 时，`vfox exec -- <command>` <Badge type="tip" text=">= 1.1.2" vertical="middle" /> 会使用版本文件配置的每个 SDK 运行：全局、会话、项目文件以及项目的旧版版本文件，顺序与优先级和 `vfox env` 读取的一致。每个 SDK 使用其最高优先级作用域指定的版本，与不带版本的 `vfox exec <sdk-name>` 相同；设为 `system` 的 SDK 交给 `PATH`。已配置的版本尚未安装、或 SDK 的插件尚未添加时，命令以退出码 1 失败，既不安装也不添加任何内容；没有配置任何 SDK 时，错误信息会提示使用 `vfox use`。旧版版本文件给出的版本是例外：没有以该名称安装时，只有当较低优先级作用域指定了已安装的版本、或文件中的版本对应某个已安装的版本（例如 `20` 对应 `20.19.5`）时，`exec` 才会运行已安装的版本并在 stderr 上说明，否则按上面的方式失败，详见下方关于旧版版本文件的提示。版本为空白的工具会被跳过（条目带属性但没有 `version` 时也是如此），与 `vfox env` 一致。

如果某个 SDK 的插件声明了它[依赖](../plugins/create/howto.md#depends)其他 SDK，`exec` 会把它们加在您指定的 SDK 之后，使用 `vfox env` 在此处会使用的版本。`exec` 不会安装它们：没有已安装的版本生效时，会在 stderr 上说明，然后照常运行命令。设为 `system` 的依赖交给 `PATH`。 <Badge type="tip" text=">= 1.1.2" vertical="middle" />

`command`: 要执行的命令

在 Unix 上，不带路径的命令名按 PATH 顺序查找，跳过目录以及当前用户没有执行权限的文件，选定 SDK 中的文件也遵循这一规则。例如，SDK 的 `bin` 目录中不可执行的 `node` 不会阻止使用 PATH 中后续可执行的 `node`。`./node` 等显式路径会直接检查，不会回退到 PATH 查找。

`args`: 传递给命令的参数

**说明**

`exec` 命令允许您在指定的 SDK 环境中临时执行命令，而无需修改当前作用域的配置。这对于以下场景特别有用：

- **IDE 集成**: 在 IDE（如 VS Code）中使用项目特定版本的 SDK
- **脚本执行**: 在 CI/CD 或构建脚本中使用特定 SDK 版本
- **临时测试**: 临时使用不同版本的 SDK 测试代码

在 Unix 上，`exec` 在环境准备好后用命令替换 vfox 自身，因此命令拥有 vfox 原来的 PID，直接接收一次 `SIGTERM`、`SIGHUP`、`SIGINT` 和 `SIGQUIT`，退出状态与没有 vfox 时相同。vfox 启动时被继承为忽略的 `SIGHUP` 或 `SIGINT` 对命令仍然忽略（例如在 `nohup` 下或后台任务中）；被继承为忽略的 `SIGQUIT`、`SIGTERM`、`SIGUSR1`、`SIGUSR2` 或 `SIGALRM` 则会丢失，因为 Go 运行时为这五个信号安装了自己的处理函数。如果命令无法启动，`exec` 会报告错误并退出。在 Windows 上，`exec` 会处理 `os.Interrupt`，等待命令结束，并返回其退出状态。 <Badge type="tip" text=">= 1.1.2" vertical="middle" />

::: tip 非交互环境

在 Docker、CI/CD 和其他非交互 Shell 中，推荐优先使用 `vfox exec`，而不是依赖 `vfox activate`。

`activate` 通过 Shell Hook 集成 vfox，而 `exec` 会为当前子进程显式准备好 SDK 环境。

```shell
vfox exec nodejs@24.14.0 -- npm install -g pnpm
vfox exec nodejs@24.14.0 -- bash -lc 'node -v && npm -v'
```

:::

::: warning Windows 批处理脚本（`.cmd` / `.bat`） <Badge type="tip" text=">= 1.1.1" vertical="middle" />

在 Windows 上，当解析到的目标是批处理脚本（`.cmd` 或 `.bat`，例如 `npm.cmd`）时，`vfox exec` 会按 `cmd.exe` 规则为可执行文件路径及参数加引号，从而安全透传 `&`、`|`、`<`、`>`、`(`、`)`、`^` 和空格。但对于引号也无法阻止 `cmd.exe` 解析的字符（`%`、`!`、`"`、回车 `CR`、换行 `LF`、`NUL`），若出现在批处理路径或参数中会被拒绝执行。如需传递这些字符，可直接调用对应的 `.exe` 主程序（如 `node`）、直接执行入口脚本，或通过 `powershell` / `sh` 包装运行。

:::

**示例**

```shell

# 使用指定版本执行命令
vfox exec nodejs@20.9.0 -- node -v

# 同时指定多个 SDK 执行命令
vfox exec nodejs@24.14.0 golang@1.25.6 -- npm install -g @qwen-code/qwen-code@latest

# 在 maven 环境中执行构建
vfox exec maven@3.9.1 -- mvn clean install

# 使用别名 x（exec 的简写）
vfox x maven@3.9.1 -- mvn clean

# 使用版本文件配置的 SDK 运行命令
vfox exec -- npm test

```

::: tip IDE 集成

在 VS Code 中，您可以使用 `exec` 命令来确保项目使用正确版本的 SDK。例如，在 `.vscode/tasks.json` 中配置：

```json
{
  "version": "2.0.0",
  "tasks": [
    {
      "label": "Run with Node.js",
      "type": "shell",
      "command": "vfox",
      "args": ["x", "nodejs@20", "--", "node", "${file}"]
    }
  ]
}
```

:::

::: tip 版本自动安装

如果指定的版本尚未安装，`exec` 命令会自动安装它。`stable` 这样的名称指的是插件现在解析出的发行版，而不是[以这个名称安装的版本](#installed-as)。

:::

::: tip 旧版本文件 <Badge type="tip" text=">= 1.1.1" vertical="middle" />

未指定版本时，`exec` 会像 `env`、`activate` 和 `doctor` 一样读取项目的版本文件，包括 `.nvmrc` 这类旧版本文件。如果这类文件给出的版本没有以该名称安装（例如已安装 `20.19.0`，文件写的是 `20`，或者文件写的是 `lts/*` 这类范围），`exec` 会像 `env` 一样运行优先级更低的作用域中已安装的版本，并在 stderr 上说明实际运行的是哪个版本。如果没有更低优先级的作用域指定已安装的版本，`exec` 会像处理直接输入的版本那样，运行该版本对应的已安装版本：文件写 `20` 就运行已安装的 `20.19.5`，写 `v2` 就运行已安装的 `2.0.0` 或链接进来的 `v2.0.0`，写范围就运行插件解析出的版本，并在 stderr 上说明。如果本机没有任何匹配的已安装版本，`exec` 会报错。如果文件里写的是看起来像版本的内容，错误里会给出相应的 `vfox install` 命令，并在同一条消息里说明：如果安装失败，或者安装之后 `exec` 仍然跑不起来，就安装一个版本并把它写入文件；如果本机已经安装了版本，消息中会列出这些版本供写入。对不是版本的内容，错误不给出安装命令，只给出后一种做法：只有当内容由字母、数字、`.`、`+`、`-` 和 `_` 组成、包含数字且没有 `x` 段时才给出命令，`lts/*` 是唯一的例外。因此像 `>=18` 这样的范围、像 `default` 这样的名称，或者像 `20;id` 这样带 shell 元字符的内容，都不会以命令的形式出现在错误信息里。`lts/*` 对应的命令会加双引号（`vfox install "nodejs@lts/*"`），因为其中的星号在 zsh 和 fish 中会被当作通配符。`.vfox.toml` 中设置的版本按原样使用：如果它没有安装，`exec` 会报错，而不会改用其他版本；版本文件中写的别名也不会被解析。

:::

::: warning 环境变量

`exec` 命令会在子进程中设置正确的环境变量（如 PATH、JAVA_HOME 等），但不会影响当前 Shell 会话。

:::

## Shell 补全 {#completion}

加载 Bash、Zsh、Fish <Badge type="tip" text=">= 1.0.13" vertical="middle" /> 或 PowerShell 的补全脚本后，按 Tab 可以补全 `vfox` 的命令和选项，以及命令所接受的 SDK： <Badge type="tip" text=">= 1.1.2" vertical="middle" />

| 命令 | 按 Tab 时提供的内容 |
|---|---|
| `use` | 有已安装版本的 SDK、它们的已安装版本和别名，以及 `<sdk>@system` |
| `exec` | 有已安装版本的 SDK、它们的已安装版本和别名 |
| `install` <Badge type="tip" text=">= 1.1.2" vertical="middle" /> | 已添加的插件、`vfox search <sdk>` 最近一次查到的版本，以及 `<sdk>@latest` |
| `uninstall` | 已安装的版本和别名 |
| `info`、`doctor`、`include-path`、`lib-path` | 已添加的插件、已安装的版本和别名 |
| `unuse`、`list`、`current`、`search`、`latest`、`cd`、`update`、`remove`、`prune`、`link`、`alias set`、`alias list`、`alias unset` | 已添加的插件 |

例如，输入 `vfox use nodejs@` 后按 Tab，会列出 Node.js 的已安装版本。

<Badge type="tip" text=">= 1.1.2" vertical="middle" /> `use`、`install`、`uninstall`、`unuse`、`remove` 和 `prune` 接受多个 SDK，按 Tab 可以逐个补全；其他命令只补全第一个参数。

补全只提供本机已有的内容：不运行插件，也不联网获取任何数据。对于 `install`，只有在 `vfox search <sdk>` 的结果仍在[缓存](../guides/configuration.md#缓存)有效期内时才会提供版本。它不会提供尚未添加的插件。名称中含有字母、数字、`.`、`_`、`+` 和 `-` 以外字符的版本不会出现在补全中。
