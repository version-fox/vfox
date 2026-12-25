# FS Library

`vfox` exposes basic path utilities to Lua plugins. Use `require("fs")` to access them. Every API works with both files and directories without exposing file-content reading or writing.

## Copy, remove, and move paths

```lua
local fs = require("fs")

fs.copy(source_path, destination_path)
fs.move(source_path, destination_path)
fs.remove(path)
```

## Create a symbolic link

```lua
local fs = require("fs")
fs.symlink(source_path, link_path)
```

Paths may be absolute or relative to the current `vfox` process. These four operations return `true` on success and raise a Lua error on failure. Directory copies and removals are recursive. Like `mv`, `move` renames when its destination is a new path and moves the source under its original basename when the destination is an existing directory.

Directory copies preserve symbolic links, including their stored targets, without traversing them. The source path passed to `symlink` is resolved relative to the current process directory, even when the link is created in a subdirectory.

## Inspect paths

```lua
local fs = require("fs")

local entries, err = fs.list(dir)   -- paths of the entries of dir, or nil and a message
local found = fs.exists(path)       -- true or false
local info, err = fs.stat(path)     -- a table, nil, or nil and a message
```

These functions take the path as an argument and run no shell, so a name with spaces, quotes, `$` or `&` needs no quoting. `~` and `$VAR` are not expanded. They pass the path on as given, without cleaning it, so `hop/../y` is the file the operating system reaches from the target of `hop` when `hop` is a link. They return `nil` and a message where the four operations above raise an error, so a missing directory needs no `pcall`.

`fs.list(dir)` returns the path of each entry of `dir`, which is `dir` as given followed by the entry's name, sorted by name. Names that start with a dot are included, unlike `ls`. Entries that are links are listed as they are, not followed. A missing directory, a file or a directory that cannot be read gives `nil` and a message.

`fs.exists(path)` returns `true` when something is at `path`, following links like `test -e`: a dangling link is `false`. It returns `false` when the path cannot be reached, for example inside a directory that cannot be read, and never raises an error.

`fs.stat(path)` returns `nil` when nothing is at `path`, also when a parent is a file, and `nil` and a message when that cannot be told, for example when a parent directory cannot be read. Otherwise it returns a table:

| Field | Meaning |
| --- | --- |
| `is_dir` | `path` is a directory, or a link to one |
| `is_file` | `path` is a regular file, or a link to one |
| `is_symlink` | `path` itself is a link; a dangling link has `is_symlink = true` and `is_dir` and `is_file` false |
| `link_target` | the target stored in the link, only when `is_symlink` is `true` |
| `executable` | `path` is a file that vfox treats as a command, as `vfox link` does to decide that a directory holds an SDK |

```lua
local fs = require("fs")

for _, path in ipairs(fs.list("/opt/sdks") or {}) do
    local info = fs.stat(path)
    if info and info.is_dir and fs.exists(path .. "/bin/tool") then
        -- ...
    end
end
```

On Windows, a directory junction, which `vfox` and `mklink /J` create, counts as a link like a symbolic link: `is_symlink` is `true` and `link_target` is its target. A file is `executable` there when its extension is listed in `PATHEXT` or is `.ps1`; elsewhere when it is a regular file, or a link to one, with an execute bit. `vfox plugin test` does not emulate another operating system for these functions: `test.load({ os = "windows" })` still reads the file system of the host.

In vfox 1.1.1 and earlier, `require("fs")` has no `list`, `exists` or `stat`, and vfox before 1.0.12 has no `fs` module. A plugin that supports older versions can test for the function:

```lua
local ok, fs = pcall(require, "fs")
if ok and fs.list then
    entries = fs.list(dir) or {}
else
    entries = list_with_ls(dir) -- the plugin's own fallback
end
```
