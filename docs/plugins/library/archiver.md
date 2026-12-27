# Archiver Library

`vfox` provides a decompression tool that supports `tar.gz`, `tgz`, `tar.xz`, `tar.bz2`, `tar.zst`, `tzst`, `zip`, and `7z`. The extension must be in lower case, so `SDK.ZIP` is not recognised, and a plain `.tar` is not supported. In Lua scripts, you can
use `require("vfox.archiver")` to access it.

**Usage**

```lua
local archiver = require("vfox.archiver")
local err = archiver.decompress("testdata/test.zip", "testdata/test")
```

Files and directories get the modification times stored in the archive, as with `tar -x`. An entry without a stored time gets
the time of the extraction. A zip entry that only has the MS-DOS date and time carries no time zone; it is read as UTC, while
`unzip` reads it as local time.
