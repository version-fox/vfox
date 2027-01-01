# Managers 标准库 <Badge type="tip" text="&gt;= 1.1.2" vertical="middle" />

`vfox` 可以告诉插件 mise、asdf、Scoop、Homebrew 和 nvm 把 SDK 安装在哪里，[`Detect`](../create/howto.md#detect) 钩子不必再各自实现这些规则。在 Lua 脚本中，你可以使用 `require("vfox.managers")` 来访问它。`vfox` 1.1.1 及更早版本没有这个库，`require` 会抛出错误。

**使用**

```lua
local managers = require("vfox.managers")

for _, i in ipairs(managers.installs({
    mise = { "node" },
    asdf = { "nodejs" },
    scoop = { "nodejs", "nodejs-lts" },
    brew = { "node", "node@22" },
    nvm = { "node" },
})) do
    print(i.manager, i.name, i.path)
    --> mise  22.14.0  /home/user/.local/share/mise/installs/node/22.14.0
end

-- 用于插件自己找到的路径，例如 PATH 中的路径：
managers.resolve("/home/user/scoop/apps/nodejs/current")
--> { manager = "scoop", name = "22.14.0", path = "/home/user/scoop/apps/nodejs/22.14.0" }
```

如需兼容旧版 `vfox`，用 `pcall` 加载，失败时改用插件自己的扫描逻辑：

```lua
local ok, managers = pcall(require, "vfox.managers")
```

**API**

| 函数 | 说明 |
| --- | --- |
| `managers.installs(names)` | 返回已安装版本的列表。`names` 的键是管理器，值是该管理器存放此 SDK 所用目录名的列表。 |
| `managers.resolve(path)` | 返回 `path` 对应的版本：`path` 可以是版本目录、其中的路径，或指向它们的链接。不属于任何管理器时返回 `nil`。 |

每个版本是一个表，包含以下字段：

| 字段 | 含义 |
| --- | --- |
| `manager` | `"mise"`、`"asdf"`、`"scoop"`、`"brew"` 或 `"nvm"`。 |
| `name` | 版本目录的名称，例如 `22.14.0`，nvm 则为 `v22.14.0`。 |
| `path` | 版本目录。SDK 可能位于更深的目录中，例如某些 Homebrew formula 的 `libexec`。 |

**查找位置**

使用第一个已设置的环境变量。值为空的变量视为未设置。

| 管理器 | 目录 | 版本 |
| --- | --- | --- |
| `mise` | `MISE_INSTALLS_DIR`、`MISE_DATA_DIR/installs`、`XDG_DATA_HOME/mise/installs`，最后是 `~/.local/share/mise/installs`，Windows 上为 `%LOCALAPPDATA%\mise\installs` | `<name>/<version>` |
| `asdf` | `ASDF_DATA_DIR`，其次 `~/.asdf` | `installs/<name>/<version>` |
| `scoop` | `SCOOP`，其次 `~/scoop`；同时还查找 `SCOOP_GLOBAL`，其次 `%ProgramData%\scoop` | `apps/<name>/<version>` |
| `brew` | `HOMEBREW_PREFIX`，其次默认前缀：macOS 上为 `/opt/homebrew` 和 `/usr/local`，Linux 上为 `/home/linuxbrew/.linuxbrew` | `Cellar/<name>/<version>` |
| `nvm` | `NVM_DIR`、`XDG_CONFIG_HOME/nvm`，最后是 `~/.nvm` | `versions/<name>/<version>`，其中 `<name>` 为 `node` |

**行为**

- 不列出指向同一目录中其他条目的链接，例如 mise 的 `22`、`latest` 和 Scoop 的 `current`。`resolve` 会沿这些链接找到版本目录，Homebrew 的 `opt` 也是如此。
- 指向其他位置的链接会列出，因为 `mise link` 创建的版本就是这种链接。
- 列表依次按上表中管理器的顺序、该管理器目录的顺序（Scoop 先用户目录，后全局目录）、传入名称的顺序和版本目录名排序，不按版本号排序。需要按版本号排序时，请使用 [`vfox.version`](./version.md)。
- 未安装的管理器不会产生结果，也不会报错。当前版本的 `vfox` 不认识的管理器同样如此。
- 名称必须是单个目录名，包含 `/` 或 `\` 时会抛出错误。
- 这个库只读取目录和环境变量，不运行任何程序。在 `vfox plugin test` 中，它只能看到 `test.load` 提供的变量，包括 `HOME`（Windows 上为 `USERPROFILE`），也不会查找 Homebrew 的默认前缀。
