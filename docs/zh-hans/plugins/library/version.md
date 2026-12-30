# Version 标准库 <Badge type="tip" text="&gt;= 1.1.2" vertical="middle" />

`vfox` 允许插件按照 `vfox list` 的排序规则比较版本号。在 Lua 脚本中，你可以使用 `require("vfox.version")` 来访问它。`vfox` 1.1.1 及更早版本没有这个库，在这些版本中 `require` 会报错。

**用法**

```lua
local version = require("vfox.version")

version.compare("3.14.0", "3.9.4")         --> 1
version.compare("1.0.0-rc10", "1.0.0-rc9") --> 1，后缀中的数字按数值比较
version.compare("2.0.0-rc1", "2.0.0")      --> -1，预发布版早于正式版
version.compare("1.0", "1.0.0")            --> 0，缺少的部分按 0 处理

version.has_prefix("21.0.8+9-tem", "21")   --> true
version.has_prefix("210.0.0", "21")        --> false
```

`Available` 需要把最新的版本放在最前面。可以这样对列表排序：

```lua
table.sort(items, function(a, b)
    return version.compare(a.version, b.version) > 0
end)
```

**API**

| 函数 | 说明 |
| --- | --- |
| `version.compare(a, b)` | `a` 比 `b` 新时返回 `1`，比 `b` 旧时返回 `-1`，两者在排序中位置相同时返回 `0`。 |
| `version.has_prefix(v, prefix)` | `v` 等于 `prefix`，或者以 `prefix` 加一个点开头时返回 `true`。`vfox use java@21` 就是这样找到 `21.0.8` 的。`prefix` 为空字符串时返回 `false`。 |

两个函数都只接受字符串。传入其他类型的参数会抛出 `string expected` 错误，数字也不例外，因为数字 `3.10` 和 `3.1` 是同一个值。

**排序规则**

- 忽略开头的 `v`：`v20.1.0` 和 `20.1.0` 位置相同。
- 带后缀的版本排在不带后缀的同一版本之前，即视为更旧。供应商名称也算后缀，因此 `21.0.8-tem` 比 `21.0.8` 旧。
- 不以数字开头的名称（例如 `dev` 或 `nightly`）比所有以数字开头的版本都旧。两个这样的名称位置相同。
- 返回 `0` 不代表两个字符串相等。判断相等请使用 `==`。

这与[语义化版本](https://semver.org/lang/zh-CN/)的优先级规则不同，例如在这里 `1.0.0-rc10` 比 `1.0.0-rc9` 新。如果你的 SDK 的版本号遵循其他规则，请保留发布方给出的顺序。
