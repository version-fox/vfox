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

-- A local SDK fixture for MSIX integration tests. No network access is needed.
PLUGIN = {
    name = "msix-probe",
    version = "0.0.1",
    description = "MSIX environment integration test fixture",
}

function PLUGIN:Available(ctx)
    return { { version = "2.0.0" }, { version = "1.0.0" } }
end

function PLUGIN:PreInstall(ctx)
    return { version = ctx.version }
end

function PLUGIN:PostInstall(ctx)
    local sdk = ctx.sdkInfo["msix-probe"]
    local marker = assert(io.open(sdk.path .. "/probe.txt", "w"))
    marker:write(sdk.version)
    marker:close()
end

function PLUGIN:EnvKeys(ctx)
    return {
        { key = "PATH", value = ctx.main.path },
        { key = "VFOX_MSIX_E2E_HOME", value = ctx.main.path },
        { key = "VFOX_MSIX_E2E_VERSION", value = ctx.main.version },
    }
end
