# FS 标准库 <Badge type="tip" text="&gt;= 1.0.12" vertical="middle" />

`vfox` 为 Lua 插件提供基本的路径工具。使用 `require("fs")` 访问这些接口。路径可以是绝对路径，也可以相对于当前工作目录。模块不提供文件内容读写能力。

在 Linux 和 macOS 上，符号链接后面的 `..` 表示链接目标目录的上级目录，与 `cp` 和 `rm` 一致。<Badge type="tip" text=">= 1.1.2" vertical="middle" />

与 `rm` 和 `mv` 一样，`fs.remove` 的路径和 `fs.move` 的源路径不能以 `..` 结尾。<Badge type="tip" text=">= 1.1.2" vertical="middle" />

## 查询路径 <Badge type="tip" text="&gt;= 1.1.2" vertical="middle" />

- `fs.list(dir)` 按名称排序，返回目录下各项的绝对路径，包括以点开头的文件。只列出一层，不跟随目录中的链接。用 `fs.list(".")` 列出当前工作目录。路径为空字符串或读取失败时返回 `nil, message`。
- `fs.exists(path)` 跟随链接。路径不存在、目标不存在或无法访问时返回 `false`。数字参数按路径字符串处理，例如 `fs.exists(12)` 会检查名为 `12` 的文件或目录是否存在。
- `fs.realpath(path)` 解析符号链接和 Windows 目录联接，返回绝对路径，失败时返回 `nil, message`。
- `fs.stat(path)` 返回下表所列信息。路径不存在时返回 `nil`，其他错误（如权限不足）返回 `nil, message`。路径末尾有分隔符时，查询的是目标目录，而非链接本身；若链接目标不存在，则返回 `nil`。

| 字段 | 含义 |
| --- | --- |
| `is_dir`、`is_file` | 跟随链接后是否为目录或普通文件。链接目标不存在时两者均为 `false`。 |
| `is_symlink`、`link_target` | 路径本身是否为符号链接或 Windows 目录联接，以及链接中保存的目标。普通路径的 `link_target` 为 `nil`。 |
| `executable` | 与 `vfox link` 的命令判断一致。在 Unix 上要求普通文件具有执行位，在 Windows 上文件扩展名须在 `PATHEXT` 中或为 `.ps1`。 |

## 创建目录和修改权限 <Badge type="tip" text="&gt;= 1.1.2" vertical="middle" />

以下修改路径的操作成功时返回 `true`，失败时抛出 Lua 错误。

- `fs.mkdir(path)` 递归创建目录。目录已存在时也会成功。
- `fs.chmod(path, "755")` 接受八进制权限字符串（`"000"` 到 `"777"`，可加前导零），不接受数字。Windows 上只校验参数并返回 `true`。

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

复制和删除目录时会递归处理其内容。与 `cp` 一样，`copy` 不允许将目录复制到其自身内部 <Badge type="tip" text=">= 1.1.2" vertical="middle" />。与 `mv` 一样，`move` 的目标是新路径时会执行重命名；目标是已有目录时，会将源路径按原 basename 移入该目录。目标是已有文件时，`move` 会用源文件替换它；将文件移到自身（或自身的硬链接）上不会改变任何内容。跨文件系统移动时会先复制源文件再删除源文件，移动失败时已有的目标文件保持不变。

复制目录时会保留符号链接及其目标，不会沿链接递归复制。在 Windows 上，被复制目录中的目录联接会作为目录联接保留（保存相同目标且不沿联接递归复制），直接将目录联接作为源路径时会复制其目标目录的内容 <Badge type="tip" text=">= 1.1.2" vertical="middle" />。`symlink` 的源路径相对于当前进程目录解析，即使链接创建在子目录中也是如此。
