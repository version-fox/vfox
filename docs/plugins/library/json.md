# JSON Library

Based on [gopher-json](https://github.com/layeh/gopher-json)

**Usage**

```lua
local json = require("json")

local obj = { "a", 1, "b", 2, "c", 3 }
local jsonStr = json.encode(obj)
local jsonObj = json.decode(jsonStr)
for i = 1, #obj do
    assert(obj[i] == jsonObj[i])
end
```

**Arrays with `null`** <Badge type="tip" text=">= 1.1.2" vertical="middle" />

A `null` in a JSON array has no Lua value, so by default `json.decode` drops it and the items after it move down one index: `json.decode('[1,null,3]')` gives `{1, 3}`. The array stays a sequence, which `ipairs`, `#`, `table.sort` and the lists a hook returns to vfox rely on.

To keep each item at its JSON index instead, pass `keepPositions`:

```lua
local t = json.decode('[1,null,3]', { keepPositions = true })
-- t[1] == 1, t[2] == nil, t[3] == 3
```

Each `null` before the last item then leaves a hole: `ipairs` stops at it, a `table.sort` comparator can get `nil`, `json.encode` refuses the table, and a hook cannot return it to vfox as a list. Read such an array by index or with `pairs`.
