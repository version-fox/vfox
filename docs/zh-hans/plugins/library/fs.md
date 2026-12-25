# FS 标准库

`vfox` 为 Lua 插件提供基本的路径工具。使用 `require("fs")` 访问这些接口。所有接口都同时支持文件和目录，但不提供文件内容读写能力。

## 复制、删除和移动路径

```lua
local fs = require("fs")

fs.copy(source_path, destination_path)
fs.move(source_path, destination_path)
fs.remove(path)
```

## 创建符号链接

```lua
local fs = require("fs")
fs.symlink(source_path, link_path)
```

路径可以是绝对路径，也可以是相对于当前 `vfox` 进程的路径。以上四个操作成功时均返回 `true`，失败时抛出 Lua 错误。复制和删除目录时会递归处理其内容。与 `mv` 一样，`move` 的目标是新路径时会执行重命名；目标是已有目录时，会将源路径按原 basename 移入该目录。

复制目录时会保留符号链接及其目标，不会沿链接递归复制。`symlink` 的源路径相对于当前进程目录解析，即使链接创建在子目录中也是如此。

## 查询路径

```lua
local fs = require("fs")

local entries, err = fs.list(dir)   -- dir 中各条目的路径，或 nil 和错误信息
local found = fs.exists(path)       -- true 或 false
local info, err = fs.stat(path)     -- 一个 table、nil，或 nil 和错误信息
```

这些函数把路径作为参数传入，不经过 shell，因此名称中含有空格、引号、`$` 或 `&` 时无需转义；`~` 和 `$VAR` 也不会被展开。路径按传入的原样使用，不做规范化：当 `hop` 是链接时，`hop/../y` 指的是操作系统从 `hop` 的目标出发到达的文件。上面四个操作抛出错误的情况，这些函数返回 `nil` 和错误信息，因此目录不存在时无需 `pcall`。

`fs.list(dir)` 返回 `dir` 中每个条目的路径，即原样的 `dir` 加上条目名称，按名称排序。与 `ls` 不同，以点开头的名称也会列出。链接条目按原样列出，不会跟随。目录不存在、是文件或不可读时，返回 `nil` 和错误信息。

`fs.exists(path)` 在 `path` 处存在内容时返回 `true`，与 `test -e` 一样跟随链接：悬空链接为 `false`。路径无法访问时（例如位于不可读的目录中）返回 `false`，从不抛出错误。

`fs.stat(path)` 在 `path` 处不存在任何内容时返回 `nil`（父路径是文件时也是如此）；无法判断时（例如父目录不可读）返回 `nil` 和错误信息。否则返回一个 table：

| 字段 | 含义 |
| --- | --- |
| `is_dir` | `path` 是目录，或指向目录的链接 |
| `is_file` | `path` 是普通文件，或指向普通文件的链接 |
| `is_symlink` | `path` 本身是链接；悬空链接的 `is_symlink` 为 `true`，`is_dir` 和 `is_file` 为 false |
| `link_target` | 链接中保存的目标，仅在 `is_symlink` 为 `true` 时存在 |
| `executable` | `path` 是 vfox 视为命令的文件，与 `vfox link` 判断目录中是否包含 SDK 时的规则相同 |

```lua
local fs = require("fs")

for _, path in ipairs(fs.list("/opt/sdks") or {}) do
    local info = fs.stat(path)
    if info and info.is_dir and fs.exists(path .. "/bin/tool") then
        -- ...
    end
end
```

在 Windows 上，目录联接（junction，`vfox` 和 `mklink /J` 创建的就是这种链接）与符号链接一样视为链接：`is_symlink` 为 `true`，`link_target` 为其目标。在 Windows 上，扩展名列在 `PATHEXT` 中或为 `.ps1` 的文件为 `executable`；在其他系统上，带有执行位的普通文件（或指向它的链接）为 `executable`。`vfox plugin test` 不会为这些函数模拟其他操作系统：`test.load({ os = "windows" })` 仍然读取宿主机的文件系统。

vfox 1.1.1 及更早版本的 `require("fs")` 没有 `list`、`exists` 和 `stat`，1.0.12 之前的 vfox 没有 `fs` 模块。需要支持旧版本的插件可以先检查函数是否存在：

```lua
local ok, fs = pcall(require, "fs")
if ok and fs.list then
    entries = fs.list(dir) or {}
else
    entries = list_with_ls(dir) -- 插件自己的后备实现
end
```
