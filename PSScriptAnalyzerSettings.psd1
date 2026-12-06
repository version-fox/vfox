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

# Settings for PSScriptAnalyzer, which the lint job in .github/workflows/ci.yml
# runs on every .ps1 file. Information-level findings (positional parameters)
# are not reported.
@{
    Severity     = @('Error', 'Warning')
    ExcludeRules = @(
        # These are CI, test and packaging scripts that print coloured progress
        # to the console, which is what Write-Host is for.
        'PSAvoidUsingWriteHost',
        # The scripts run on PowerShell 7, which reads UTF-8 without a BOM, and
        # most start with `#!/usr/bin/env pwsh`, which a BOM would break.
        'PSUseBOMForUnicodeEncodedFile'
    )
}
