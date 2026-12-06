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

--- !!! DO NOT EDIT OR RENAME !!!
PLUGIN = {}

--- !!! MUST BE SET !!!
--- Plugin name
PLUGIN.name = "java_with_metadata"
--- Plugin version
PLUGIN.version = "0.0.1"
-- Repository URL
PLUGIN.repository = "https://github.com/version-fox/vfox-plugin-template"

PLUGIN.notes = {
    "",
}

--- !!! OPTIONAL !!!
--- Plugin description
PLUGIN.description = "xxx"
-- minimum compatible vfox version
PLUGIN.minRuntimeVersion = "0.2.2"

PLUGIN.manifestUrl = "manifest.json"

PLUGIN.legacyFilenames = {
    ".node-version",
    ".nvmrc",
}
