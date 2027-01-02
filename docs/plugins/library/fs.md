# FS Library <Badge type="tip" text="&gt;= 1.0.12" vertical="middle" />

`vfox` exposes basic path utilities to Lua plugins. Use `require("fs")` to access them. Paths may be absolute or relative to the current working directory. The module does not expose file-content reading or writing.

On Linux and macOS, `..` after a symbolic link leads out of the directory the link points to, as it does for `cp` and `rm`. <Badge type="tip" text=">= 1.1.2" vertical="middle" />

`fs.remove` and the source of `fs.move` may not end in `..`, as with `rm` and `mv`. <Badge type="tip" text=">= 1.1.2" vertical="middle" />

## Inspect paths <Badge type="tip" text="&gt;= 1.1.2" vertical="middle" />

- `fs.list(dir)` returns the absolute paths of the immediate entries, sorted by name, including dot files. It does not follow links in the listing. Use `fs.list(".")` for the working directory. An empty path returns `nil, message`, as do other failures.
- `fs.exists(path)` follows links and returns `false` for missing or inaccessible paths and dangling links. A numeric argument is treated as a path string, so `fs.exists(12)` checks for a file or directory named `12`.
- `fs.realpath(path)` resolves symbolic links and Windows junctions and returns an absolute path, or `nil, message` on failure.
- `fs.stat(path)` returns the fields below, `nil` for a missing path, or `nil, message` for other errors such as permission denied. A trailing path separator looks up the target directory rather than the link itself; a dangling link with a trailing separator returns `nil`.

| Field | Meaning |
| --- | --- |
| `is_dir`, `is_file` | Whether the target is a directory or a regular file. Both are `false` for dangling links. |
| `is_symlink`, `link_target` | Whether the path itself is a symlink or Windows junction, and its stored target. Other paths have a `nil` target. |
| `executable` | Uses the same command check as `vfox link`. Unix requires a regular file with an execute bit. Windows accepts file extensions in `PATHEXT` and `.ps1`. |

## Create directories and change permissions <Badge type="tip" text="&gt;= 1.1.2" vertical="middle" />

The operations from here on return `true` on success and raise a Lua error on failure.

- `fs.mkdir(path)` creates missing parent directories and succeeds if the directory already exists.
- `fs.chmod(path, "755")` takes an octal permission string (`"000"` through `"777"`, optionally with a leading zero). Numeric arguments raise an error. On Windows it validates the arguments and returns `true` without changing the file.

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

Directory copies and removals are recursive. Like `cp`, `copy` refuses to copy a directory into itself <Badge type="tip" text=">= 1.1.2" vertical="middle" />. Like `mv`, `move` renames when its destination is a new path and moves the source under its original basename when the destination is an existing directory. When the destination is an existing file, `move` replaces it with the source file; moving a file onto itself (or onto a hard link of itself) changes nothing. A move across file systems copies the source and then removes it, and a failed move leaves an existing destination file unchanged.

Directory copies preserve symbolic links, including their stored targets, without traversing them. On Windows, junctions inside a copied directory are kept as junctions with the same stored target and are not traversed, and a junction given as the source copies its target <Badge type="tip" text=">= 1.1.2" vertical="middle" />. The source path passed to `symlink` is resolved relative to the current process directory, even when the link is created in a subdirectory.
