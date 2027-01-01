# Version Library <Badge type="tip" text="&gt;= 1.1.2" vertical="middle" />

`vfox` lets plugins compare version numbers the way `vfox list` orders them. In Lua scripts, use `require("vfox.version")` to access it. `vfox` 1.1.1 and earlier do not have this library, and `require` raises an error there.

**Usage**

```lua
local version = require("vfox.version")

version.compare("3.14.0", "3.9.4")         --> 1
version.compare("1.0.0-rc10", "1.0.0-rc9") --> 1, the numbers in a suffix compare as numbers
version.compare("2.0.0-rc1", "2.0.0")      --> -1, a pre-release is older than its release
version.compare("1.0", "1.0.0")            --> 0, a missing part counts as 0

version.has_prefix("21.0.8+9-tem", "21")   --> true
version.has_prefix("210.0.0", "21")        --> false
```

`Available` has to return the newest version first. This sorts its list:

```lua
table.sort(items, function(a, b)
    return version.compare(a.version, b.version) > 0
end)
```

**API**

| Function | Description |
| --- | --- |
| `version.compare(a, b)` | Returns `1` when `a` is newer than `b`, `-1` when it is older, and `0` when both have the same place in the order. |
| `version.has_prefix(v, prefix)` | Returns `true` when `v` is `prefix` or starts with `prefix` and a dot, which is how `vfox use java@21` finds `21.0.8`. An empty `prefix` gives `false`. |

Both functions take strings only. Any other argument raises a `string expected` error, also a number, because the number `3.10` is the same as `3.1`.

**Order**

- A leading `v` is ignored: `v20.1.0` and `20.1.0` have the same place.
- Any suffix comes before the version without it. This includes a vendor name, so `21.0.8-tem` is older than `21.0.8`.
- A name that does not start with a number, such as `dev` or `nightly`, is older than every version that does. Two such names have the same place.
- `0` does not mean that the two strings are equal. Use `==` for that.

This is not the precedence of [Semantic Versioning](https://semver.org), for example `1.0.0-rc10` is newer than `1.0.0-rc9` here. If the versions of your SDK follow other rules, keep the order that its publisher gives.
