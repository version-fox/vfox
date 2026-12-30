# Json标准库

`vfox` 提供的 `json` 库是基于 [gopher-json](https://github.com/layeh/gopher-json) 实现的。

**使用**

```shell
local json = require("json")

local obj = { "a", 1, "b", 2, "c", 3 }
local jsonStr = json.encode(obj)
local jsonObj = json.decode(jsonStr)
for i = 1, #obj do
    assert(obj[i] == jsonObj[i])
end
```

**包含 `null` 的数组** <Badge type="tip" text=">= 1.1.2" vertical="middle" />

JSON 数组中的 `null` 在 Lua 中没有对应的值，因此 `json.decode` 默认会丢弃它，之后的元素依次前移一位：`json.decode('[1,null,3]')` 得到 `{1, 3}`。这样数组仍是一个序列，`ipairs`、`#`、`table.sort` 以及钩子返回给 vfox 的列表都依赖这一点。

如需让每个元素保持其在 JSON 中的位置，请传入 `keepPositions`：

```lua
local t = json.decode('[1,null,3]', { keepPositions = true })
-- t[1] == 1, t[2] == nil, t[3] == 3
```

此时最后一个元素之前的每个 `null` 都会留下空洞：`ipairs` 会在此停止，`table.sort` 的比较函数可能收到 `nil`，`json.encode` 会拒绝编码该表，钩子也不能把它作为列表返回给 vfox。请按索引或用 `pairs` 读取这样的数组。
