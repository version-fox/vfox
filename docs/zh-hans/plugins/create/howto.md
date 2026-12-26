# 创建插件

## 插件里有什么

目录结构如下:

```shell
    .
    ├── README.md
    ├── LICENSE
    └── hooks
        └── available.lua
        └── env_keys.lua
        └── post_install.lua
        └── pre_install.lua
        ....
    └── lib
        └── xxx.lua
        └── xxx.lua
        └── xxx.lua
    └── metadata.lua

```

- `hooks` 目录用于存放插件的钩子函数。**一个钩子函数对应一个`.lua`文件。**
- `lib` 目录用于存放插件依赖的 Lua 模块。`vfox` 不会自行执行这些文件：钩子通过 `require("name")` 加载，`require("a.b")` 加载 `a/b.lua`。先搜索 `hooks`，后搜索 `lib`，所以 `hooks/name.lua` 会盖住 `lib/name.lua`。**放在其他目录下的文件无法用 `require` 加载，除非插件自己把该目录加入 `package.path`。** 使用 `main.lua`（而非 `metadata.lua` 加 `hooks`）的插件，搜索路径只有插件目录本身，因此 `lib/name.lua` 要写成 `require("lib.name")`。
- `metadata.lua` 插件的元数据信息。用于描述插件的基本信息，如插件名称、版本等。它设置 `PLUGIN` 表的字段。`vfox` 会读取 `name`（必填）、`version`、`description`、`homepage`、`license`、`notes`、`minRuntimeVersion`（需要更新版本 `vfox` 的插件会被拒绝）、`updateUrl` 和 `manifestUrl`（`vfox update` 据此查找更新）、`legacyFilenames` 以及 `shadowHints`。其他字段（例如 `depends` 或拼错的字段名）会被忽略，且没有任何警告。
- `README.md` 插件的说明文档。
- `LICENSE` 插件的许可证。

::: warning 插件模板
为了方便插件的开发，我们提供了一个插件模板，你可以直接使用[vfox-plugin-template](https://github.com/version-fox/vfox-plugin-template)创建一个插件。
:::

## 钩子概览

`vfox`支持的所有钩子函数列表。

| 钩子                                            | **必须** | 描述                                    |
| :---------------------------------------------- | :------- | :-------------------------------------- |
| [hooks/available.lua](#available)               | ✅       | 列举所有可用版本                        |
| [hooks/pre_install.lua](#preinstall)            | ✅       | 解析版本号并返回预安装信息,如下载地址等 |
| [hooks/env_keys.lua](#envkeys)                  | ✅       | 配置环境变量                            |
| [hooks/post_install.lua](#postinstall)          | ❌       | 执行额外的操作, 如编译源码等            |
| [hooks/pre_use.lua](#preuse)                    | ❌       | 在切换版本之前, 提供修改版本的机会      |
| [hooks/parse_legacy_file.lua](#parselegacyfile) | ❌       | 自定义解析遗留文件                      |
| [hooks/pre_uninstall.lua](#preuninstall)        | ❌       | 删除之前进行额外操作                    |
| [hooks/fingerprint.lua](#fingerprint)           | ❌       | 报告能标识一次安装的事实，让对它的改动能被发现 |
| [hooks/detect.lua](#detect)                     | ❌       | 查找本机上 `vfox` 没有安装的 SDK，供 `vfox link --detect` 使用 |
| [hooks/paths.lua](#paths)                       | ❌       | 报告已安装 SDK 的目录，供 `vfox include-path` 和 `vfox lib-path` 使用 |

每个钩子都可以从全局 `RUNTIME` 表中读取当前 vfox 的运行时信息：`RUNTIME.osType`、
`RUNTIME.archType`、`RUNTIME.version` 和 `RUNTIME.pluginDirPath`。下面的 `ctx` 表只包含
各钩子特有的值。

`RUNTIME.osType` 和 `RUNTIME.archType` 是 Go 的 `GOOS` 与 `GOARCH` 名称，例如 `linux` 和 `amd64`；`RUNTIME.version` 是 `vfox` 的版本。`RUNTIME.pluginDirPath` 是插件自身的目录：`$VFOX_HOME/plugin/<name>`（默认为 `~/.vfox/plugin/<name>`），在 `vfox plugin run` 和 `vfox plugin test` 下则是传入的目录。它不表示 SDK 的安装位置，因为 `storage.sdkPath` 可以把 SDK 放到别处；`PostInstall` 可以从 `ctx.rootPath` 和 `ctx.sdkInfo` 得到安装的路径。

`RUNTIME.githubBaseUrl` 和 `RUNTIME.githubApiBaseUrl` 是用户的
[`github.baseUrl`](../../guides/configuration.md#插件注册表地址) 所选的 GitHub 网页地址和 API 地址，未设置时分别为
`https://github.com` 和 `https://api.github.com`（`vfox plugin test` 和 `vfox plugin run` 不读取用户配置，也是这两个值）。
自行构造 GitHub URL 的插件可以用它们来使用用户的镜像。vfox 1.1.1 及更早版本没有这两个字段，因此请保留默认值：

```lua
local api = RUNTIME.githubApiBaseUrl or "https://api.github.com"
```

::: warning 捕获错误之后的闭包
当 `pcall` 捕获到错误时，所有仍在运行的函数都会与它们之前创建的闭包断开：闭包和函数不再共享局部变量，
此后任何一方的赋值，另一方都看不到。错误在辅助函数或通过 `require` 加载的模块中被捕获时也是如此。
在 Lua 5.1 中二者会保持共享；这是 `vfox` 所用 Lua 库的一个[尚未修复的 bug](https://github.com/yuin/gopher-lua/issues/448)。

请把共享的值放在表的字段中，或者作为参数传给闭包：

```lua
local found = false
local state = { found = false }
local function wrong() return found end
local function right() return state.found end

pcall(error, "caught")

found = true
state.found = true
print(wrong(), right()) --- false true
```

:::

## 必须实现的钩子函数

### PreInstall

返回预安装信息， 例如具体版本号、下载源等信息。 `vfox`会帮你提前将这些文件下载到特定目录下。如果文件是 `.tar.gz`、`.tgz`、`.tar.xz`、`.tar.bz2`、`.tar.zst`、`.tzst`、`.zip` 或 `.7z`，`vfox` 会直接帮你解压。扩展名必须是小写。其他文件（包括普通的 `.tar`）会原样移动到安装目录，可在 `PostInstall` 中处理。

远程地址会被下载、校验 checksum 并解压。本地文件路径会被原样移动（不是复制）到安装目录，不会解压。每个本地文件的 checksum 会在移动该文件之前校验。如果之后安装失败（包括 `PostInstall` 失败），已移动的本地文件会被移回原处。如果某个文件无法移回（例如原路径上已有其他文件），这些文件会保留在各版本目录旁以 `kept-` 开头的目录中，错误信息会给出其位置。为目录提供的 checksum 会被忽略。不支持 `file://`。

`vfox`默认从下载链接中获取文件名，如果下载链接最后一项不是有效的文件名，可以通过在链接末尾附加 Fragment 来指定文件名，以便于`vfox`识别文件格式并解压。 如：`https://example.com/1234567890#/filename.zip`

`ctx.version` 是要安装的版本，即用户在 `@` 之后输入的内容，或 `.vfox.toml` 中写的内容，所以 `1`、`lts/*` 这类不完整的版本要由 `PreInstall` 自己解析。它返回的版本会成为安装的名字：对 `sdk@1` 返回 `ctx.version`，会安装出名为 `1` 的版本。对命令行中输入的版本，`vfox` 在调用钩子之前会做两处改动：`vfox install` 和 `vfox exec` 会去掉开头的 `v`（已存在同名版本时除外），`vfox install` 还会把 `latest` 换成 [`Available`](#available) 返回的第一个版本。以下情况中 `latest` 仍会原样传给钩子：`vfox exec <sdk>@latest`、`vfox plugin run`，以及 `.vfox.toml` 中写的是 `latest`（`vfox install --all`，或不带版本的 `vfox install <sdk>`）。想在这些情况下支持它的插件需要自己解析。

返回结果中没有 `version` 是错误，`vfox` 不会询问用户：返回 `{}` 时报 `plugin [PreInstall] method error: no version number provided`，返回 `nil` 时报 `no installable runtime provided`。只有在终端中输入不带版本的 `vfox install <sdk>`，并且项目的 `.vfox.toml` 没有指定该 SDK 的版本时，`vfox` 才会询问是否从可用版本中选择，而且是在 `PreInstall` 运行之前。要用自己的消息报错，请参阅[钩子中的错误](#钩子中的错误)。

返回的版本，以及 `addition` 中每一项的 `name` 和 `version`，都会成为文件夹名的一部分，所以不能是 `.` 或 `..`，也不能包含 `/` 或 `\`。对这样的结果，`vfox` 会在写入任何内容之前拒绝，并报错，例如 `plugin [PreInstall] method error: invalid version "x/.."`（`addition` 中的项则为 `invalid addition name` 或 `invalid addition version`）。请求的版本可以包含斜杠（例如 `lts/*`），只要 `PreInstall` 把它解析成不含斜杠的版本即可。

要在下载前检查编译路径，请把即将**返回**的版本号传给 `ctx.installPathFor(version)`，而不是传入 `lts/*` 这样的请求。它返回 `PostInstall` 在 `ctx.sdkInfo[PLUGIN.name].path` 中拿到的主运行时路径，版本号无效时返回 `nil, message`。它不会创建任何文件或目录。请直接使用返回的路径，不要自行拼接，因为它已考虑 `VFOX_HOME`、`storage.sdkPath` 和插件别名。用 `install --as` 安装时，路径由副本名称决定，与参数无关。旧版 vfox 没有这个函数，请先用 `if ctx.installPathFor then` 判断。

`ctx.installedSdks` 列出已安装的版本，以版本号为键，结构与 `PreUse` 中相同（用 `vfox install --as` 做出的副本不在其中）。另一个 `vfox` 此时正在安装或重新安装的版本也在其中；如果返回的是这样的版本，`vfox` 会等那次安装结束后再次调用 `PreInstall`。如果 `PreInstall` 运行期间另一次安装改变了这个列表，`vfox` 也会再次调用它，所以一次安装中 `PreInstall` 可能被调用不止一次。不要在其中做不能重复的事，例如下载或向用户提问：`vfox` 会下载它返回的内容。`PostInstall` 不能安装一个会被本插件的 `PreInstall` 映射到正在安装的版本上的版本：那次安装会等待运行它的这次安装，所以会立即失败并说明原因。在普通的 `vfox install` 中，如果返回的版本已经安装，`vfox` 会提示已安装，不再下载。插件更改了版本命名时，可以借此返回已有安装所用的名字，避免同一个版本以两个名字安装两次。`vfox install --as` 和 `vfox install --reinstall` 时该表为空，版本按输入的写法解析，副本或重新安装的版本的内容来自 `PreInstall` 为它返回的结果，与没有这个表时相同。插件不能返回副本的名字，`vfox` 会拒绝；`vfox install --as` 仍在制作该副本时也是如此。

**位置**: `hooks/pre_install.lua`

```lua
function PLUGIN:PreInstall(ctx)
    --- 要安装的版本，与用户输入的一致，可能不完整，例如 "1"
    local version = ctx.version
    --- 当前运行的 vfox 版本
    local runtimeVersion = RUNTIME.version
    --- 已安装的版本（以版本号为键），与 PreUse 相同
    --- 例如已安装 "OTP-29.1.2"：
    --- local sdkInfo = ctx.installedSdks['OTP-29.1.2']
    local installedSdks = ctx.installedSdks
    return {
        --- 版本号
        version = "xxx",
        --- 文件地址, 可以是远程地址（http:// 或 https://）或者本地文件路径 [可选]
        url = "xxx",
        --- 下载链接的请求头 [可选]
        headers = {
            ["xxx"] = "xxx",
        },
        --- 备注信息 [可选]
        note = "xxx",
        --- SHA256 checksum [optional]
        sha256 = "xxx",
        --- md5 checksum [optional]
        md5 = "xxx",
        --- sha1 checksum [optional]
        sha1 = "xxx",
        --- sha512 checksum [optional]
        sha512 = "xxx",
        --- 额外需要的文件 [optional]
        addition = {
            {
                --- additional file name !
                name = "xxx",
                --- 其余同上
            }
        }
    }
end
```

用来指定文件名的 Fragment 必须以 `/` 开头且含有 `.`：`#filename.zip` 会被忽略。没有这样的 Fragment 时，如果下载链接路径的最后一项不含 `.`，`vfox` 会从重定向后的链接中取文件名。文件名无法识别为压缩包的文件不会被解压，安装仍会显示成功。

checksum 是下载文件的纯十六进制摘要。末尾的换行或空格、`sha256sum` 输出的整行、`sha256:` 前缀，都会使安装以 `checksum error` 失败。请使用小写：`vfox` 1.1.1 及更早版本不接受大写。`sha256`、`md5`、`sha1`、`sha512` 中每个非空的值都必须匹配；`vfox` 1.1.1 及更早版本只按此顺序校验第一个，且不校验本地文件。如果都为空，则不校验文件。

### Available

返回当前可用版本列表。如果没有可用版本，请返回空数组；如果无法读取版本列表，请抛出错误。

`vfox install <sdk>@latest` 和 `vfox use <sdk>@latest` 取列表中的第一项，不论它的版本号是多少，所以请把 `latest` 应当代表的版本放在第一位。

**位置**: `hooks/available.lua`

```lua
function PLUGIN:Available(ctx)
    --- 用户输入附带的参数, 数组
    local args = ctx.args
    return {
        {
            version = "xxxx",
            note = "LTS",
            addition = {
                {
                    name = "npm",
                    version = "8.8.8",
                }
            }
        }
    }
end
```

::: warning 缓存

`vfox` 只缓存 `Available` 返回的非空结果，默认缓存时间为 `12h`。如果结果为空，下次搜索会再次调用该钩子。请查看[配置#缓存](../../guides/configuration.md#%E7%BC%93%E5%AD%98)。

带插件参数的搜索（例如 `vfox search <sdk-name> --no-cache`）不使用缓存，每次都会调用该钩子。如果插件通过这类参数刷新列表，也应删除插件目录下的 `.available.cache`，这样之后不带参数的搜索也能得到新结果。

:::

### EnvKeys

告诉`vfox`当前 SDK 需要配置的环境变量有哪些。

**位置**: `hooks/env_keys.lua`

```lua
function PLUGIN:EnvKeys(ctx)
    local mainSdkInfo = ctx.main
    local mainPath = mainSdkInfo.path
    local mainVersion = mainSdkInfo.version
    local mainName = mainSdkInfo.name
    local sdkInfo = ctx.sdkInfo['sdk-name']
    local path = sdkInfo.path
    local version = sdkInfo.version
    local name = sdkInfo.name
    return {
        {
            key = "JAVA_HOME",
            value = mainPath
        },
        --- 注意, 如果需要设置多个PATH路径, 只需要传递多个PATH即可,vfox将会自动去重并按配置顺序设置
        {
            key = "PATH",
            value = mainPath .. "/bin"
        },
        {
            key = "PATH",
            value = mainPath .. "/bin2"
        }
    }
end
```

`ctx.main.path` 是用来拼接 `PATH` 和 `JAVA_HOME` 等变量的目录。`ctx.path` 的值与它相同，`ctx.sdkInfo` 中以插件名为键的那一项的 `path` 也相同。`vfox` 为正在使用的版本设置 shell 环境时，它是所在作用域的链接：`<项目>/.vfox/sdks/<sdk>`、`~/.vfox/sdks/<sdk>` 或会话目录中的链接，指向该版本的运行时目录。`vfox` 也会直接传入运行时目录本身来调用这个钩子，例如在 `vfox exec` 和 `vfox doctor` 中，以及 `vfox use` 切换后检查该版本时。

在所有能拿到 `ctx.sdkInfo` 的钩子里，主运行时以插件名为键，每个 `addition` 以 `PreInstall` 返回的 `name` 为键。在 `vfox` 1.1.1 及更早的版本中，安装完成之后运行的钩子（例如 `EnvKeys` 和 `PreUninstall`）只用 `add-<name>` 列出附加包。现在所有钩子里都同时有这个键，因此遍历整个表的插件会遇到同一个附加包两次。

## 可选钩子函数

::: warning
如果不需要这些钩子函数，请**删除对应的`.lua`文件**!
:::

### PostInstall

拓展点，在`PreInstall`执行之后调用，用于执行额外的操作， 如编译源码等。根据需要实现。

**位置**: `hooks/post_install.lua`

```lua
function PLUGIN:PostInstall(ctx)
    --- 本次安装的目录：<安装根目录>/<sdk>/v-<版本>
    local rootPath = ctx.rootPath
    local runtimeVersion = RUNTIME.version
    --- 根据PreInstall返回的name获取
    local sdkInfo = ctx.sdkInfo['sdk-name']
    --- 文件存放路径
    local path = sdkInfo.path
    local version = sdkInfo.version
    local name = sdkInfo.name
end
```

解压后的运行时位于 `ctx.rootPath` 之中，路径为 `ctx.sdkInfo['sdk-name'].path`。`ctx.rootPath` 既不是安装根目录（`$VFOX_HOME/cache`，设置了 `storage.sdkPath` 时则为该目录），也不是该 SDK 在其中的目录。

`PostInstall` 的返回值会被忽略。要报告失败，请抛出错误（见[钩子中的错误](#钩子中的错误)）。

用 `vfox install --as` 安装的副本，`sdkInfo.version` 是副本的名字（例如 `3.12-db`），也是它所在目录的名字。`PreInstall` 仍然以用户请求的版本（例如 `3.12`）调用，它返回的版本则是副本实际解析到的版本。

### PreUse

当用户使用 `vfox use` 的时候，会调用插件的 `PreUse` 函数。它可以把用户输入的版本换成另一个已安装的版本。
`ctx.installedSdks` 只包含各版本的安装。用 `vfox install --as` 做出的副本不在其中，因为它只能通过自己的名字选中。它是以版本为键的表，没有顺序，需要顺序时请自行对键排序。

- 如果 `PreUse` 返回带非空 `version` 的表，`vfox` 会原样使用该版本，它必须已经安装。之后不再做前缀匹配，所以写成 `return { version = ctx.version }` 时，`vfox use sdk@21` 会报 `sdk@21 is not installed`。
- 如果返回 `nil` 或 `{}`，则由 `vfox` 解析用户的输入：先找名称完全相同的已安装版本，否则取名称以输入内容加 `.` 开头的最新已安装版本。`21` 能匹配 `21.0.12+8-tem`，`21.0.12` 则不能。
- 其他返回值，例如 `return "1.2.3"`，会报错。

**位置**: `hooks/pre_use.lua`

```lua
function PLUGIN:PreUse(ctx)
    local runtimeVersion = RUNTIME.version
    --- 用户输入的版本
    local version = ctx.version
    --- 用户之前环境中设置的版本
    local previousVersion = ctx.previousVersion

    --- 已安装的 SDK 信息（使用版本字符串作为键）
    --- 例如，如果你安装了版本 "1.19.2"，使用：
    --- local sdkInfo = ctx.installedSdks['1.19.2']
    --- 只有已安装版本的完整名称才有对应条目：输入 "1" 时可能为 nil
    local sdkInfo = ctx.installedSdks[version]
    if sdkInfo == nil then
        --- 让 vfox 自己解析用户输入的内容
        return nil
    end
    local path = sdkInfo.path
    local name = sdkInfo.name
    local sdkVersion = sdkInfo.version

    --- 当前工作目录
    local cwd = ctx.cwd

    --- 用户输入的 scope 信息，值为 global/project/session 其中之一
    local scope = ctx.scope

    --- 返回版本信息
    return {
        version = sdkVersion,
    }
end
```

### ParseLegacyFile

解析其他配置文件，以确定工具的版本。例如，`nvm` 的 `.nvmrc` 文件、`SDKMAN` 的 `.sdkmanrc` 文件等。

::: danger
该钩子函数必须配合 `legacyFilenames` 配置项使用, 告诉`vfox` 你的插件支持解析哪些文件。
:::

::: tip 策略配置
在实现此钩子函数时，你可以通过 `ctx.strategy` 获取用户配置的解析策略。详细的策略配置请参考[配置文档](../../guides/configuration.md#兼容版本文件)。
:::

::: tip 副本
`getInstalledVersions()` 只包含各版本的安装。用 `vfox install --as` 做出的副本不在其中，因为它只能通过自己的名字选中。
:::

`ctx.getInstalledVersions()` 按从新到旧返回版本，顺序与 `vfox list` 相同：数字按数值比较（`10.0.0` 在 `9.0.0` 之前），预发布版本排在对应的正式版之后（`2.0.0` 在 `2.0.0-rc1` 之前），不以数字开头的名称（如 `dev`）排在最后。

**位置**: `metadata.lua`

```lua
--- 当前插件支持解析的遗留文件名列表, 例如: .nvmrc, .node-version, .sdkmanrc
PLUGIN.legacyFilenames = {
    '.nvmrc',
    '.node-version',
}
```

**位置**: `hooks/parse_legacy_file.lua`

```lua
function PLUGIN:ParseLegacyFile(ctx)
    --- 文件名
    local filename = ctx.filename
    --- 文件路径
    local filepath = ctx.filepath
    --- 解析策略 (latest_installed, latest_available, specified)
    local strategy = ctx.strategy
    --- 获取当前插件已安装的版本列表
    --- 该函数不接受参数：用点号调用，不能用冒号
    local versions = ctx.getInstalledVersions()

    return {
        --- 返回具体版本号
        version = "x.y.z"
    }
end
```

### PreUninstall

在卸载 SDK 之前执行的钩子函数。如果插件需要在卸载之前执行一些操作，可以实现这个钩子函数。例如清理缓存、删除配置文件等。

**位置**: `hooks/pre_uninstall.lua`

```lua
function PLUGIN:PreUninstall(ctx)
    local mainSdkInfo = ctx.main
    local mainPath = mainSdkInfo.path
    local mversion = mainSdkInfo.version
    local mname = mainSdkInfo.name
    --- 其他 SDK 信息, PreInstall中返回的`addition`字段, 通过name获取
    local sdkInfo = ctx.sdkInfo['sdk-name']
    local path = sdkInfo.path
    local version = sdkInfo.version
    local name = sdkInfo.name
end
```

### Fingerprint

有些 SDK 在安装之后会自己改动自己：`flutter upgrade` 会把它的 git 检出移到另一个提交，`npm install -g npm` 会替换 npm。`vfox` 按目录管理版本，光靠自己没办法发现 `flutter@3.47.4` 已经不再是 3.47.4。

这个钩子返回能标识一次安装的事实。`vfox` 会在安装完成之后（以及 `vfox link` 之后）调用它，把结果保存在该版本的回执里。之后 `vfox use` 和 `vfox doctor` 会再次调用它，事实不一致时给出警告，所有插件的提示内容和处理办法（`vfox install --reinstall`）都是一样的。

只返回能标识 SDK 本身的内容。用户本来就该做的改动，比如全局包，不能算在里面。没有什么可检查的时候返回 `nil`。

::: warning 注意
每次 `vfox use` 都会运行这个钩子。它只能读取，不能访问网络，而且必须很快（远低于 50 毫秒）。读几个文件是正确的做法，启动进程则不是。
:::

**位置**: `hooks/fingerprint.lua`

```lua
function PLUGIN:Fingerprint(ctx)
    --- 主运行时目录
    local path = ctx.path
    local version = ctx.version
    --- 其他 SDK 信息，与 PostInstall 中相同
    local sdkInfo = ctx.sdkInfo['sdk-name']

    --- 一个扁平的事实表，值按文本比较。
    return {
        facts = {
            head = read_git_head(path),
        },
    }
end
```

::: tip 链接的 SDK
用 `vfox link` 登记的 SDK 同样会记录事实，但它们发生变化时只提示一下：那个 SDK 不归 `vfox` 所有。
:::

### Detect

这个钩子用来找出本机上已经存在、但不是 `vfox` 安装的 SDK，例如系统包管理器、IDE 或 CI runner 装的 JDK。`vfox link --detect <sdk>` 会调用它，并把返回的内容链接进来。

返回 SDK 的目录（也就是 `EnvKeys` 直接或通过 `vfox` 建立的链接收到的 `ctx.main.path`）和链接时使用的名字。名字会原样使用，所以请取用户会输入的名字，比如 `21.0.3-tem`。它必须以字母或数字开头，之后可以包含字母、数字、`.`、`_`、`+` 和 `-`。`latest` 和 `system` 是保留名称。

名字不符合要求或没有 `path` 的条目，`vfox` 会跳过并给出提示。与前面条目重名的条目会直接丢弃，不显示消息。如果同名版本已经存在、名字是该 SDK 的别名、已有链接的版本指向同一路径、路径位于 `vfox` 自己的目录（已安装的版本、`sdks` 链接、插件）内，或者该目录看起来不像该插件的 SDK，`vfox` 同样会跳过并给出提示。与已链接版本比较路径时，不会解析其中的链接。

`ctx` 是空表。需要平台信息时请使用 `RUNTIME`。

**位置**: `hooks/detect.lua`

```lua
function PLUGIN:Detect(ctx)
    local found = {}
    for _, home in ipairs(candidate_homes()) do
        local release = read_release_file(home)
        if release then
            table.insert(found, {
                version = release.version .. "-" .. release.vendor,
                path = home,
                note = "found in " .. home, -- 可选
            })
        end
    end
    return found
end
```

### Paths

编译工具需要 SDK 的头文件和库，而只有插件知道它们在已安装版本里的位置。这个 hook 告诉 `vfox` 这些位置：`vfox include-path <sdk>[@<version>]` 打印 `include` 目录，`vfox lib-path <sdk>[@<version>]` 打印 `lib` 目录，Makefile 或生成 ninja 文件的脚本可以直接使用。在 Makefile 中：

```makefile
PYTHON_INCLUDE := $(shell vfox include-path python)
PYTHON_LIB := $(shell vfox lib-path python)
ifndef PYTHON_INCLUDE
$(error vfox include-path python failed)
endif
ifndef PYTHON_LIB
$(error vfox lib-path python failed)
endif
CFLAGS += -I"$(PYTHON_INCLUDE)"
LDFLAGS += -L"$(PYTHON_LIB)"
```

返回以名称为键的目录表。`vfox` 目前读取 `include` 和 `lib`；其他名称可以报告，但目前没有命令打印它们。每个值都必须是已存在目录的绝对路径。`vfox` 只检查被请求的那个目录。它会清理该路径；如果清理后的路径指向的是另一个目录（链接后面跟着 `..` 时可能如此），则保留原路径。没有可报告的内容时返回 `nil`。

与其他 hook 文件不同，加载插件时不会运行 `hooks/paths.lua`：`vfox` 在第一次需要这个 hook 时才运行它，且只运行一次。因此插件自己用 `require` 使用的同名模块和这个 hook 出现之前一样工作，文件里的错误也只在用到这个 hook 的命令中出现。同样的原因，其他 hook 要调用定义在 `hooks/paths.lua` 里的 `PLUGIN:Paths`，需要先 `require("paths")`。不是函数的 `PLUGIN.Paths` 不会被当作这个 hook。

::: tip
只有 `vfox include-path` 和 `vfox lib-path` 会调用这个 hook，`vfox use`、`vfox env` 等其他命令都不会。它仍然只能读取文件，不能使用网络。
:::

**位置**: `hooks/paths.lua`

```lua
function PLUGIN:Paths(ctx)
    --- 已安装版本的主运行时目录
    local path = ctx.path

    return {
        paths = {
            include = path .. "/include",
            lib = path .. "/lib",
        },
    }
end
```

### shadowHints

这是元数据，不是钩子。`vfox use` 之后，如果 SDK 的某个命令没有被运行，因为 `PATH` 里更靠前的位置还有别的可执行文件，`vfox` 会告诉用户。插件了解常见的“罪魁祸首”，所以可以说明该怎么处理。每一项匹配遮蔽它的可执行文件路径的一部分（不区分大小写），并附上一段说明，还可以附一个链接。

`match` 出现在路径中的每一项都会显示，顺序与列表相同，因此请为每条说明选择尽可能具体的 `match`。路径按操作系统的写法比较：`/` 不会被换成 `\`，需要两种写法时请分别列出。`match` 为空的项会被跳过。

**位置**: `metadata.lua`

```lua
PLUGIN.shadowHints = {
    {
        match = "pnpm",
        message = "pnpm installed its own node. Run `pnpm remove -g node`.",
        url = "https://github.com/version-fox/vfox-nodejs/blob/main/docs/pnpm.md",
    },
}
```

检测“被遮蔽”本身由 `vfox` 对所有插件统一完成，不需要再在 `PreUse` 里扫描 `PATH`。

## 钩子中的错误

要在 `PreInstall` 或 `PostInstall` 中终止安装，请用字符串抛出错误：

```lua
error("1.2.3 is not available for " .. RUNTIME.osType)
```

`vfox` 会打印 `plugin [PreInstall] method error: <文件>:<行号>: <消息>` 和 Lua 调用栈，以状态码 1 退出，并且不会留下已安装的版本。如果抛出的是表，则只会显示为 `table: 0x...`。

不要在钩子中调用 `os.exit`。它会让 `vfox` 自身以该状态码直接退出，不显示任何消息；在 `PostInstall` 中还会留下未完成的安装。在 `vfox plugin run` 和 `vfox plugin test` 下，它会变成 Lua 错误。

## 测试插件

直接对本地插件运行 Lua 断言，无需安装插件：

```shell
vfox plugin test .
vfox plugin run . PreInstall --input '{"version":"latest"}' --json
```

HTTP fixture、环境覆盖、hook 输入及 CI 边界请参阅[测试与调试插件](./testing.md)。真实安装测试应在一次性 CI runner 或 VM 中执行。

## 插件示例

<https://github.com/version-fox/vfox-nodejs>

你可以参考这个插件来开发自己的插件。

## 向官方插件存储库提交插件

`vfox`可以允许自定义安装插件，比如:

```shell
vfox add --source https://github.com/version-fox/vfox-nodejs/releases/download/v0.0.5/vfox-nodejs_0.0.5.zip
```

为了使你的用户更轻松，你可以将插件添加到官方插件存储库中，以列出你的插件并使用较短的命令轻松安装，比如 `vfox add nodejs`。

具体步骤请查看[如何将插件提交到索引仓库](./howto_registry.md)。
