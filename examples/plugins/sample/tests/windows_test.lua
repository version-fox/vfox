-- Copyright 2026 Han Li and contributors
--
-- Licensed under the Apache License, Version 2.0 (the "License");
-- you may not use this file except in compliance with the License.
-- You may obtain a copy of the License at
--
--   http://www.apache.org/licenses/LICENSE-2.0
--
-- Unless required by applicable law or agreed to in writing, software
-- distributed under the License is distributed on an "AS IS" BASIS,
-- WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
-- See the License for the specific language governing permissions and
-- limitations under the License.

local test = require("vfox.test")
local plugin = test.load({
    os = "windows",
    arch = "amd64",
    env = { VFOX_SAMPLE_MIRROR = "https://mirror.example.com" },
})

local archive = plugin:PreInstall({ version = "1.2.3" })
assert(archive.url == "https://mirror.example.com/sample-1.2.3-windows-amd64.zip")
local keys = plugin:EnvKeys({ main = { path = "sdk-directory" } })
assert(keys[1].key == "PATH" and keys[1].value == "sdk-directory/bin")

-- No HTTP handler: an accidental network request fails in the default offline mode.
local ok, err = pcall(function()
    plugin:Available({})
end)
assert(not ok and tostring(err):find("HTTP is disabled offline", 1, true))
