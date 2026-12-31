# Managers Library <Badge type="tip" text="&gt;= 1.1.2" vertical="middle" />

`vfox` tells plugins where mise, asdf, Scoop, Homebrew and nvm keep what they installed, so that a [`Detect`](../create/howto.md#detect) hook does not need its own copy of these rules. In Lua scripts, use `require("vfox.managers")` to access it. `vfox` 1.1.1 and earlier do not have this library, and `require` raises an error there.

**Usage**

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

-- For a path the plugin found itself, on PATH for example:
managers.resolve("/home/user/scoop/apps/nodejs/current")
--> { manager = "scoop", name = "22.14.0", path = "/home/user/scoop/apps/nodejs/22.14.0" }
```

To support older versions of `vfox`, load it with `pcall` and fall back to a scan of your own:

```lua
local ok, managers = pcall(require, "vfox.managers")
```

**API**

| Function | Description |
| --- | --- |
| `managers.installs(names)` | Returns a list of the installed versions. `names` maps a manager to a list of the directory names it uses for your SDK. |
| `managers.resolve(path)` | Returns the version that `path` is, is in, or links to, or `nil` when it belongs to none of the managers. |

A version is a table with these fields:

| Field | Meaning |
| --- | --- |
| `manager` | `"mise"`, `"asdf"`, `"scoop"`, `"brew"` or `"nvm"`. |
| `name` | The name of the version's directory, such as `22.14.0`, or `v22.14.0` for nvm. |
| `path` | The versioned directory. The SDK can be deeper inside it, such as in `libexec` for some Homebrew formulas. |

**Where it looks**

The first variable that is set decides. An empty variable counts as not set.

| Manager | Directory | Versions |
| --- | --- | --- |
| `mise` | `MISE_INSTALLS_DIR`, `MISE_DATA_DIR/installs`, `XDG_DATA_HOME/mise/installs`, then `~/.local/share/mise/installs`, or `%LOCALAPPDATA%\mise\installs` on Windows | `<name>/<version>` |
| `asdf` | `ASDF_DATA_DIR`, then `~/.asdf` | `installs/<name>/<version>` |
| `scoop` | `SCOOP`, then `~/scoop`; and also `SCOOP_GLOBAL`, then `%ProgramData%\scoop` | `apps/<name>/<version>` |
| `brew` | `HOMEBREW_PREFIX`, then the default prefixes: `/opt/homebrew` and `/usr/local` on macOS, `/home/linuxbrew/.linuxbrew` on Linux | `Cellar/<name>/<version>` |
| `nvm` | `NVM_DIR`, `XDG_CONFIG_HOME/nvm`, then `~/.nvm` | `versions/<name>/<version>`, where `<name>` is `node` |

**Behavior**

- Links to another entry of the same directory are not listed, such as `22` and `latest` of mise or `current` of Scoop. `resolve` follows them to the versioned directory, and `opt` of Homebrew as well.
- A link that leads elsewhere is listed, because `mise link` makes such versions.
- The list is ordered by manager as in the table above, then by the manager's directory (for Scoop, user before global), then by your names, then by the directory names. It is not sorted by version; use [`vfox.version`](./version.md) for that.
- A manager that is not installed adds nothing and raises no error. The same goes for a manager that this version of `vfox` does not know.
- A name must be the name of one directory. Names that contain `/` or `\` raise an error.
- The library only reads directories and environment variables, and runs no program. In `vfox plugin test` it sees the variables of `test.load` only, `HOME` (`USERPROFILE` on Windows) included, and does not look in the default Homebrew prefixes.
