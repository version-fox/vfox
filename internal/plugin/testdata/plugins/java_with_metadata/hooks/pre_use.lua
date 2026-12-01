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

--- When user invoke `use` command, this function will be called to get the
--- valid version information.
--- @param ctx table Context information
function PLUGIN:PreUse(ctx)
    --- user input version
    local version = ctx.version
    --- installed sdks - now keyed by version string
    local sdkInfo = ctx.installedSdks["1.0.0"]
    if sdkInfo then
        local path = sdkInfo.path
        local name = sdkInfo.name
        local sdkVersion = sdkInfo.version
    end

    --- working directory
    local cwd = ctx.cwd

    printTable(ctx)

    --- user input scope
    local scope = ctx.scope

    if scope == "global" then
        print("return 9.9.9")
        return {
            version = "9.9.9",
        }
    end

    if scope == "project" then
        print("return 10.0.0")
        return {
            version = "10.0.0",
        }
    end

    print("return 1.0.0")

    return {
        version = "1.0.0",
    }
end
