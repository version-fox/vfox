# Process Library <Badge type="tip" text="&gt;= 1.1.2" vertical="middle" />

`vfox` can run a program for a Lua plugin from a program name and a list of arguments. Use `require("vfox.process")` to access it. No shell is involved, so nothing in an argument is split, expanded or quoted, and a path with spaces or a version with a `;` needs no care, also for [`msiexec`](#msi-packages-on-windows). [Batch files](#batch-files-on-windows) refuse some characters. `os.execute` and `io.popen` still take a command for the shell.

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
    error(err, 0) -- it could not be started
end
if not r.ok then
    error("configure failed with status " .. tostring(r.code or r.signal) .. ": " .. r.stderr, 0)
end

local git = process.which("git") -- an absolute path, or nil
```

## Run a program

`process.run(options)` waits for the program to end. Only `program` is required.

| Option | Meaning |
| --- | --- |
| `program` | A name is looked up on `PATH`. A path (anything with a `/`, or a `\` on Windows) is used as it is, relative to `cwd`. |
| `args` | A list of strings, one for each argument. Use `tostring` for a number. |
| `cwd` | The directory to run in. The default is the directory `vfox` runs in. |
| `env` | Changes to the environment of `vfox`: a string sets a variable and `false` removes it. If it sets `PATH`, `program` is looked up there. |
| `stdin` | `"inherit"` passes on the input of `vfox`. Without it the input is empty. |
| `stdout` | `"capture"` (default) returns the output, `"inherit"` shows it, `"discard"` drops it. |
| `stderr` | The same, or `"stdout"` to send it where `stdout` goes. |
| `timeout` | Seconds, fractions allowed. After that the program and what it started are killed. There is no timeout by default. |

Captured output is kept in memory. Use `"inherit"` or `"discard"` for a long build log.

The result is a table:

| Field | Meaning |
| --- | --- |
| `ok` | `true` when the program ended in time with status 0. |
| `code` | The exit status, or `nil` when the program was killed. |
| `signal` | The signal that ended the program, such as `"SIGKILL"`, or `nil`. Always `nil` on Windows. |
| `timed_out` | `true` when the timeout was reached. |
| `stdout`, `stderr` | The captured output, or `nil` when it was not captured. |

A program that ran and failed is a result. A program that cannot be started, for example because it is not found or `cwd` does not exist, returns `nil, message`. A wrong option, such as an unknown name, a number in `args` or a NUL byte, raises a Lua error.

## Timeout

- On Unix the program gets a process group of its own, on Windows a job object, and the timeout kills all of it. A process that left the group, such as a daemon, is not killed. If it keeps captured output open, `run` returns about two seconds after the timeout.
- If a process that the program left in the background keeps captured output open, `run` waits for it, up to the timeout. Without a timeout it waits until that process ends. Use `"discard"` or `"inherit"` when you start a daemon.
- On Unix a program with a timeout cannot read from the terminal. Leave `timeout` out if it asks the user something.
- When `vfox` is interrupted, for example with Ctrl+C, a program with a timeout is killed too.

## Find a program

`process.which(name)` returns the absolute path of a program, or `nil`. It uses the lookup of [`vfox exec`](../../usage/core-commands.md) on the `PATH` of `vfox`. On Windows a name stands for a `.com`, `.exe`, `.bat` or `.cmd` file, in the order of `PATHEXT`.

## Batch files on Windows

`cmd.exe` runs `.cmd` and `.bat` files and reads their arguments itself. As in `vfox exec`, `run` therefore returns `nil, message` when the path or an argument of such a file contains `%`, `!`, `"`, a line break or a NUL byte. The message names the argument.

## MSI packages on Windows <Badge type="tip" text=">= 1.1.2" vertical="middle" /> {#msi-packages-on-windows}

`msiexec` wants the value of a property in quotes, not the whole argument. `run` and `vfox exec` write it that way, so give the value as it is, without quotes of your own:

```lua
local r, err = process.run({
    program = "msiexec",
    args = { "/a", msi, "/qn", "TARGETDIR=" .. path }, -- path may contain spaces
    timeout = 600,
})
```

A quote in a value becomes part of the value. `msiexec` shows its usage in a window and waits when it does not understand its options, even with `/qn`, so set a `timeout`.

## Older vfox versions

Older versions of `vfox` do not have this module. A plugin that supports them can fall back to `os.execute`:

```lua
local ok, process = pcall(require, "vfox.process")
if ok then
    local r, err = process.run({ program = "make", cwd = path, stdout = "inherit", stderr = "inherit" })
    assert(r, err)
    assert(r.ok, "make failed")
else
    -- quote the path for the shell yourself here
    assert(os.execute('cd "' .. path .. '" && make') == 0, "make failed")
end
```

## Tests

`vfox plugin test` disables `process.run`. Replace it with a Lua function, as shown in [Test and debug a plugin](../create/testing.md). `process.which` works there and looks at the real `PATH`. In `vfox plugin run`, inherited output goes to stderr.
