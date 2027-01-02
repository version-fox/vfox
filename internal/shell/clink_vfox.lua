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

-- https://chrisant996.github.io/clink/clink.html#extending-clink
local vfox_sdk_table = {}
clink.argmatcher("vfox"):nofiles():setdelayinit(function(vfox)
    if #vfox_sdk_table ~= 0 then
        return
    end

    local current_timestamp = os.time()
    local file_name = os.getenv("USERPROFILE") .. "\\vfox_available.txt"
    local file_available = io.open(file_name, "r")
    if file_available then
        local file_timestamp = tonumber(file_available:read("*l"))
        -- A file without a timestamp is unusable, e.g. never completely written: list the plugins again.
        if file_timestamp and current_timestamp - file_timestamp <= 24 * 60 * 60 then
            for line in file_available:lines() do
                table.insert(vfox_sdk_table, line)
            end
        end
        file_available:close()
    end

    if #vfox_sdk_table == 0 then
        -- Without a writable cache file the list still completes, it's just not cached.
        file_available = io.open(file_name, "w")
        if file_available then
            file_available:write(current_timestamp .. "\n")
        end
        local vfox_available = io.popen("vfox available")
        if vfox_available then
            for line in vfox_available:lines() do
                local name = line:gsub("%c%[%d+m", ""):match("^  (%S+)%s+[✓✗]")
                if name then
                    table.insert(vfox_sdk_table, name)
                    if file_available then
                        file_available:write(name .. "\n")
                    end
                end
            end
            vfox_available:close()
        end
        if file_available then
            file_available:close()
        end
    end

    local function vfox_ls_func()
        local pre, ls = "", {}
        local vfox_ls = io.popen("vfox ls")
        if not vfox_ls then
            return ls
        end
        for line in vfox_ls:lines() do
            line = line:gsub("%c%[%d+m", "")
            local txt = line:match("^[ ┬└│─├]*(%S.*)")
            if txt then
                if line:find("^├") or line:find("^└") then
                    -- The first level of the tree is the SDKs.
                    pre = txt
                    ls[pre] = false
                elseif line:find("^│") or line:find("^ ") then
                    -- The second level is their versions, which can have any name. The name
                    -- can be followed by "(linked → path)" and "[alias: ...]".
                    ls[pre] = true
                    table.insert(ls, pre .. "@" .. txt:match("^(%S+)"))
                end
            end
        end
        vfox_ls:close()
        return ls
    end
    local function vfox_sdk_func()
        local ls, res = vfox_ls_func(), {}
        for k, v in pairs(ls) do
            if type(v) == "boolean" then
                table.insert(res, k)
            end
        end
        return res
    end
    local function vfox_sdk_version_func()
        local ls, res = vfox_ls_func(), {}
        for k, v in pairs(ls) do
            if v then
                table.insert(res, v == true and k or v)
            end
        end
        return res
    end

    local vfox_sdk = clink.argmatcher():nofiles():addarg(vfox_sdk_func):addflags("--help", "-h")
    local vfox_list = clink.argmatcher():nofiles():addarg(vfox_sdk_func):addflags("--json", "--help", "-h")
    local vfox_use = clink
        .argmatcher()
        :nofiles()
        :addarg(vfox_sdk_version_func)
        :addflags("--global", "-g", "--session", "-s", "--project", "-p", "--unlink", "--help", "-h")
    local vfox_unuse = clink
        .argmatcher()
        :nofiles()
        :addarg(vfox_sdk_func)
        :addflags("--global", "-g", "--session", "-s", "--project", "-p", "--help", "-h")
    local vfox_update =
        clink.argmatcher():nofiles():addarg(vfox_sdk_func):addflags("--all", "-a", "--check", "--help", "-h")
    local vfox_exec = clink.argmatcher():nofiles():addarg(vfox_sdk_version_func):addflags("--help", "-h")
    local vfox_help = clink.argmatcher():nofiles():addflags("--help", "-h")
    local vfox_shell =
        clink.argmatcher():nofiles():addarg("bash", "zsh", "pwsh", "fish", "clink", "nushell"):addflags("--help", "-h")
    local vfox_uninstall =
        clink.argmatcher():nofiles():addarg(vfox_ls_func):addflags("--skip-installer-cleanup", "--help", "-h")
    local vfox_install = clink
        .argmatcher()
        :nofiles()
        :addarg({
            onadvance = function()
                return 0
            end,
            vfox_sdk_func,
        })
        :addflags("--all", "-a", "--yes", "-y", "--reinstall", "--use", "-u", "--as", "--locked", "--help", "-h")

    -- The value of a flag, for which there is nothing to offer.
    local vfox_value = clink.argmatcher():addarg({})
    local vfox_file = clink.argmatcher():addarg(clink.filematches)
    local vfox_prune = clink
        .argmatcher()
        :nofiles()
        :addarg({
            onadvance = function()
                return 0
            end,
            vfox_sdk_func,
        })
        :addflags("--dry-run", "--yes", "-y", "--help", "-h")
    local vfox_link = clink
        .argmatcher()
        :nofiles()
        :addarg(vfox_sdk_func)
        :addarg(function(word, word_index, line_state)
            -- With --detect the command takes no directory. The line can hold other commands too.
            -- The space is for a --detect that ends the line, after the cursor.
            local line = line_state:getline():sub(line_state:getcommandoffset()):match("^[^&|]*") .. " "
            if line:find("%s%-%-detect%s") or line:find("%s%-%-detect=[1tT]") then
                return {}
            end
            return clink.dirmatches(word)
        end)
        :addflags("--force", "-f", "--detect", "--yes", "-y", "--help", "-h")
    local vfox_alias = clink
        .argmatcher()
        :nofiles()
        :addarg("set" .. vfox_sdk, "list" .. vfox_list, "ls" .. vfox_list, "unset" .. vfox_sdk)
        :addflags("--help", "-h")
    local vfox_doctor = clink
        .argmatcher()
        :nofiles()
        :addarg(vfox_sdk_version_func)
        :addflags("--json", "--report", "--ignore" .. vfox_value, "--adopt", "--help", "-h")
    local vfox_directory = clink.argmatcher():nofiles():addarg(vfox_sdk_version_func):addflags("--help", "-h")
    local vfox_plugin_test = clink
        .argmatcher()
        :nofiles()
        :addarg(clink.dirmatches)
        :addflags("--file" .. vfox_file, "--online", "--timeout" .. vfox_value, "--help", "-h")
    local vfox_plugin_run = clink.argmatcher():nofiles():addarg(clink.dirmatches):addflags(
        "--input" .. vfox_value,
        "--input-file" .. vfox_file,
        "--offline",
        "--os" .. vfox_value,
        "--env-type" .. vfox_value,
        "--arch" .. vfox_value,
        "--json",
        "--timeout" .. vfox_value,
        "--help",
        "-h"
    )
    local vfox_plugin = clink
        .argmatcher()
        :nofiles()
        :addarg("test" .. vfox_plugin_test, "run" .. vfox_plugin_run)
        :addflags("--help", "-h")

    vfox:addarg(
        "add"
            .. clink
                .argmatcher()
                :nofiles()
                :addarg({
                    onadvance = function()
                        return 0
                    end,
                    function(word, word_index, line_state)
                        local res, line = {}, line_state:getline()
                        for _, v in ipairs(vfox_sdk_table) do
                            -- Plain text: a name like gcc-arm-none-eabi is not a pattern.
                            if not line:find(v, 1, true) then
                                table.insert(res, v)
                            end
                        end
                        return res
                    end,
                })
                :addflags(
                    "--source",
                    "-s",
                    "--alias",
                    "--replace",
                    "--link" .. clink.argmatcher():addarg(clink.dirmatches),
                    "--help",
                    "-h"
                ),
        "use" .. vfox_use,
        "u" .. vfox_use,
        "unuse" .. vfox_unuse,
        "info" .. clink.argmatcher():nofiles():addarg(vfox_sdk_func):addflags("--format", "-f", "--help", "-h"),
        "remove" .. clink.argmatcher():nofiles():addarg(vfox_sdk_func):addflags("--yes", "-y", "--help", "-h"),
        "search" .. vfox_list,
        "update" .. vfox_update,
        "available" .. vfox_help,
        "upgrade" .. vfox_help,
        "current" .. vfox_sdk,
        "c" .. vfox_sdk,
        "list" .. vfox_list,
        "ls" .. vfox_list,
        "uninstall" .. vfox_uninstall,
        "un" .. vfox_uninstall,
        "install" .. vfox_install,
        "i" .. vfox_install,
        "latest" .. vfox_sdk,
        "lock" .. clink.argmatcher():nofiles():addflags("--check", "--json", "--help", "-h"),
        "prune" .. vfox_prune,
        "link" .. vfox_link,
        "ln" .. vfox_link,
        "alias" .. vfox_alias,
        "doctor" .. vfox_doctor,
        "include-path" .. vfox_directory,
        "lib-path" .. vfox_directory,
        "plugin" .. vfox_plugin,
        "env"
            .. clink.argmatcher():nofiles():addflags(
                "--shell" .. vfox_shell,
                "-s" .. vfox_shell,
                "--cleanup",
                "-c",
                "--json",
                "-j",
                "--full",
                "--help",
                "-h"
            ),
        "activate" .. vfox_shell,
        "config"
            .. clink
                .argmatcher()
                :nofiles()
                :addarg(function()
                    local res, vfox_config = {}, io.popen("vfox config -l")
                    if not vfox_config then
                        return res
                    end
                    for line in vfox_config:lines() do
                        local txt = line:gsub("%c%[%d+m", ""):match("^(%S+)")
                        if txt then
                            table.insert(res, txt)
                        end
                    end
                    vfox_config:close()
                    return res
                end)
                :addflags("--list", "-l", "--unset", "-un", "--help", "-h"),
        "migrate" .. clink.argmatcher():addflags("--help", "-h"),
        "cd" .. clink.argmatcher():nofiles():addarg(vfox_sdk_func):addflags("--plugin", "-p", "--help", "-h"),
        "exec" .. vfox_exec,
        "x" .. vfox_exec,
        "help",
        "h"
    ):addflags("--debug", "--help", "-h", "--version", "-v", "-V")
end)

local vfox_setenv = function(str)
    local key, val = str:match('^set "([^=]+)=(.*)"')
    if key and val then
        local value = val ~= "" and val or nil
        if os.getenv(key) ~= value then
            return os.setenv(key, value)
        end
    end
end

local vfox_filter = function() end
local vfox_task = coroutine.create(function()
    os.setenv("__VFOX_SHELL", "clink")
    os.setenv("__VFOX_PID", tostring(os.getpid()))
    -- vfox activate only drops the state of another shell when __VFOX_PID is not this shell's.
    os.setenv("__VFOX_CURTMPPATH", nil)
    os.setenv("__VFOX_ORIG_PATH", nil)
    local vfox_activate = io.popen("vfox activate clink")
    if vfox_activate then
        for line in vfox_activate:lines() do
            vfox_setenv(line)
        end
        vfox_activate:close()
    end
    os.execute("vfox env -c")
    vfox_filter = function()
        local env = io.popen("vfox env -s clink")
        if not env then
            return
        end
        for line in env:lines() do
            vfox_setenv(line)
        end
        env:close()
    end
end)
clink.runcoroutineuntilcomplete(vfox_task)

local vfox_prompt = clink.promptfilter(30)
function vfox_prompt:filter()
    clink.promptcoroutine(vfox_filter)
end
