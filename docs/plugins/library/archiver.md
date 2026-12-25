# Archiver Library

`vfox` provides a decompression tool that supports `tar.gz`, `tgz`, `tar.xz`, `tar.bz2`, `tar.zst`, `tzst`, `zip`, and `7z`. The extension must be in lower case, so `SDK.ZIP` is not recognised, and a plain `.tar` is not supported. In Lua scripts, you can
use `require("vfox.archiver")` to access it.

**Usage**

```lua
local archiver = require("vfox.archiver")
local err = archiver.decompress("testdata/test.zip", "testdata/test")
```
