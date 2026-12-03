# Copyright 2026 Han Li and contributors
#
# Licensed under the Apache License, Version 2.0 (the "License");
# you may not use this file except in compliance with the License.
# You may obtain a copy of the License at
#
#   http://www.apache.org/licenses/LICENSE-2.0
#
# Unless required by applicable law or agreed to in writing, software
# distributed under the License is distributed on an "AS IS" BASIS,
# WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
# See the License for the specific language governing permissions and
# limitations under the License.

# Fish completion uses the same command definitions as the vfox CLI.
function __vfox_fish_complete
    set -l args (commandline -opc)
    set -l current (commandline -ct)

    # The CLI disables completion after -- and would execute the command.
    if contains -- -- $args
        return
    end

    if string match -q -- '-*' "$current"
        # Ask for all flags and let Fish filter the prefix.
        # Never pass a literal --, which would execute the command instead.
        set -a args -
    end

    # A parent Zsh may have left SHELL set to zsh. Request plain candidates.
    set -lx SHELL fish
    command $args --generate-shell-completion 2>/dev/null
end

complete -c vfox -f -a '(__vfox_fish_complete)'
