# Process 标准库 <Badge type="tip" text="&gt;= 1.1.2" vertical="middle" />

`vfox` 可以为 Lua 插件运行程序：给出程序名和参数列表即可。使用 `require("vfox.process")` 访问。整个过程不经过 shell，参数不会被拆分、展开或加引号，因此带空格的路径或含 `;` 的版本号都无需特殊处理，对 [`msiexec`](#msi-packages-on-windows) 也是如此。[批处理文件](#windows-批处理文件)会拒绝某些字符。`os.execute` 和 `io.popen` 仍然接收交给 shell 执行的命令。

```lua
local process = require("vfox.process")

local r, err = process.run({
    program = "./configure",
    args = { "--prefix=" .. path .. "/release" },
    cwd = path,
    env = { CC = "gcc", GIT_DIR = false },
    stdout = "inherit",
    timeout = 600,
})
if r == nil then
    error(err, 0) -- 程序无法启动
end
if not r.ok then
    error("configure failed with status " .. tostring(r.code or r.signal) .. ": " .. r.stderr, 0)
end

local git = process.which("git") -- 绝对路径或 nil
```

## 运行程序

`process.run(options)` 会等待程序结束。只有 `program` 是必填项。

| 选项 | 含义 |
| --- | --- |
| `program` | 程序名会在 `PATH` 中查找。路径（含 `/`，在 Windows 上也包括 `\`）按原样使用，相对于 `cwd`。 |
| `args` | 字符串列表，每一项是一个参数。数字请先用 `tostring` 转换。 |
| `cwd` | 运行目录，默认为 `vfox` 的当前目录。 |
| `env` | 对 `vfox` 环境变量的修改：字符串表示设置，`false` 表示删除。如果设置了 `PATH`，则在其中查找 `program`。 |
| `stdin` | `"inherit"` 使用 `vfox` 的标准输入。不设置时输入为空。 |
| `stdout` | `"capture"`（默认）返回输出，`"inherit"` 直接显示，`"discard"` 丢弃。 |
| `stderr` | 同上，另可用 `"stdout"` 将其送往 `stdout` 的去向。 |
| `timeout` | 秒数，可以是小数。超时后会终止程序及其启动的进程。默认没有超时。 |

捕获的输出保存在内存中。构建日志较长时，请使用 `"inherit"` 或 `"discard"`。

返回的结果是一个表：

| 字段 | 含义 |
| --- | --- |
| `ok` | 程序在超时前结束且退出码为 0 时为 `true`。 |
| `code` | 退出码；程序被终止时为 `nil`。 |
| `signal` | 结束程序的信号，例如 `"SIGKILL"`，否则为 `nil`。在 Windows 上始终为 `nil`。 |
| `timed_out` | 达到超时时间时为 `true`。 |
| `stdout`、`stderr` | 捕获的输出；未捕获时为 `nil`。 |

程序运行后失败，仍会返回结果表。程序无法启动（例如找不到程序，或 `cwd` 不存在）时返回 `nil, message`。选项有误（例如未知的选项名、`args` 中的数字或 NUL 字节）时抛出 Lua 错误。

## 超时

- 在 Unix 上程序会拥有自己的进程组，在 Windows 上使用作业对象，超时后会终止其中的所有进程。已离开进程组的进程（例如守护进程）不会被终止。如果它仍占用被捕获的输出，`run` 会在超时约两秒后返回。
- 如果程序留在后台的进程仍占用被捕获的输出，`run` 会等待它，最长到超时为止。没有设置超时时，会一直等到该进程结束。启动守护进程时请使用 `"discard"` 或 `"inherit"`。
- 在 Unix 上，设置了超时的程序无法从终端读取输入。如果程序需要向用户提问，请不要设置 `timeout`。
- `vfox` 被中断（例如按下 Ctrl+C）时，设置了超时的程序也会被终止。

## 查找程序

`process.which(name)` 返回程序的绝对路径，找不到时返回 `nil`。它使用与 [`vfox exec`](../../usage/core-commands.md) 相同的查找规则，在 `vfox` 自身的 `PATH` 中查找。在 Windows 上，程序名对应 `.com`、`.exe`、`.bat` 或 `.cmd` 文件，顺序由 `PATHEXT` 决定。

## Windows 批处理文件

`.cmd` 和 `.bat` 文件由 `cmd.exe` 运行，参数也由它自行解析。因此与 `vfox exec` 一样，如果这类文件的路径或参数包含 `%`、`!`、`"`、换行符或 NUL 字节，`run` 会返回 `nil, message`，并在消息中指出是哪个参数。

## Windows 上的 MSI 安装包 <Badge type="tip" text=">= 1.1.2" vertical="middle" /> {#msi-packages-on-windows}

`msiexec` 要求引号只包住属性的值，而不是整个参数。`run` 和 `vfox exec` 会按这种方式书写，因此请直接给出值，不要自己加引号：

```lua
local r, err = process.run({
    program = "msiexec",
    args = { "/a", msi, "/qn", "TARGETDIR=" .. path }, -- path 可以包含空格
    timeout = 600,
})
```

值中的引号会成为值的一部分。如果 `msiexec` 无法理解选项，即使使用了 `/qn`，它也会弹出用法窗口并一直等待，因此请设置 `timeout`。

## 旧版 vfox

旧版 `vfox` 没有这个模块。需要兼容旧版的插件可以回退到 `os.execute`：

```lua
local ok, process = pcall(require, "vfox.process")
if ok then
    local r, err = process.run({ program = "make", cwd = path, stdout = "inherit", stderr = "inherit" })
    assert(r, err)
    assert(r.ok, "make failed")
else
    -- 这里需要自行为 shell 给路径加引号
    assert(os.execute('cd "' .. path .. '" && make') == 0, "make failed")
end
```

## 测试

`vfox plugin test` 会禁用 `process.run`。可以用 Lua 函数替换它，参见[测试与调试](../create/testing.md)。`process.which` 在测试中可用，查找的是真实的 `PATH`。在 `vfox plugin run` 中，继承的输出会进入 stderr。
