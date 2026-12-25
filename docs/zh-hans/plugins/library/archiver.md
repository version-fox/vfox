# Archiver 标准库

`vfox` 提供了解压工具, 支持`tar.gz`、`tgz`、`tar.xz`、`tar.bz2`、`tar.zst`、`tzst`、`zip`、`7z`。扩展名必须是小写（`SDK.ZIP` 不会被识别），也不支持普通的 `.tar`。在Lua脚本中，你可以使用`require("vfox.archiver")`来访问它。
例如：

**Usage**

```lua
local archiver = require("vfox.archiver")
local err = archiver.decompress("testdata/test.zip", "testdata/test")
```
