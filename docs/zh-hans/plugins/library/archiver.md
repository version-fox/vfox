# Archiver 标准库

`vfox` 提供了解压工具, 支持`tar.gz`、`tgz`、`tar.xz`、`tar.bz2`、`zip`、`7z`，以及 `tar.zst`、`tzst` <Badge type="tip" text=">= 1.0.12" vertical="middle" />。扩展名必须是小写（`SDK.ZIP` 不会被识别），也不支持普通的 `.tar`。在Lua脚本中，你可以使用`require("vfox.archiver")`来访问它。
例如：

**Usage**

```lua
local archiver = require("vfox.archiver")
local err = archiver.decompress("testdata/test.zip", "testdata/test")
```

与 `tar -x` 一样，解压出的文件和目录会保留归档中存储的修改时间；没有存储时间的条目使用解压时的时间。只有 MS-DOS 日期和时间的 zip 条目不包含时区信息，会按 UTC 读取，而 `unzip` 按本地时间读取。
