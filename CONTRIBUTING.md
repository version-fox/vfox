# Contributing to vfox

We love your input! We want to make contributing to this project as easy and transparent as possible, whether it's:

- Reporting a bug
- Discussing the current state of the code
- Submitting a fix
- Proposing new features
- Becoming a maintainer

## We Develop with Github

We use github to host code, to track issues and feature requests, as well as accept pull requests.

## We Use [Github Flow](https://docs.github.com/en/get-started/using-github/github-flow), So All Code Changes Happen Through Pull Requests

Pull requests are the best way to propose changes to the codebase. We actively welcome your pull requests:

1. Fork the repo and create your branch from `main`.
2. If you've added code that should be tested, add tests.
3. Ensure the test suite passes.
4. Make sure your coding style remains consistent
5. Issue that pull request!

## Any contributions you make will be under the Apache 2.0 Software License

In short, when you submit code changes, your submissions are understood to be under the same [Apache 2.0 License](./LICENSE) that covers the project. Feel free to contact the maintainers if that's a concern.

## Report bugs using Github's [issues](https://github.com/version-fox/vfox/issues)

We use GitHub issues to track public bugs. Report a bug by [opening a new issue](https://github.com/version-fox/vfox/issues/new/choose); it's that easy!

## Use a Consistent Coding Style

- When documenting a new feature, add its first vfox release version as a `<Badge type="tip" text=">= x.y.z" vertical="middle" />` in both the English and zh-hans pages. For features not yet released, use the next version. Place the badge beside the heading, sentence, list item or table cell that describes the feature. Preserve existing heading anchors when placing badges on headings (use an explicit `{#existing-anchor}` if needed).
- We follow the coding style suggested by the Go community. That's [Effective Go](https://golang.org/doc/effective_go.html) and the [Go Code Review Comments](https://github.com/golang/go/wiki/CodeReviewComments).
- You can try running `go fmt` and `go vet` for style unification
- CI checks the formatting of Go (`gofmt -l .`), Lua (`stylua --check .`, settings in `stylua.toml`), shell scripts (`shfmt -d install.sh scripts/*.sh completions/bash_autocomplete`, settings in `.editorconfig`), the Fish completion (`fish_indent --check completions/vfox.fish`), the Zsh completion (`shuck format --check --dialect zsh completions/zsh_autocomplete` and `zsh -n completions/zsh_autocomplete`), PowerShell scripts (`Invoke-Formatter` with `PSScriptAnalyzerFormatSettings.psd1`; rewrite a file in `pwsh` with `$f = '<file>'; Set-Content -LiteralPath $f -NoNewline -Encoding utf8NoBOM -Value (Invoke-Formatter -ScriptDefinition (Get-Content -LiteralPath $f -Raw) -Settings ./PSScriptAnalyzerFormatSettings.psd1)`) and text files (`editorconfig-checker`, settings in `.editorconfig` and `.editorconfig-checker.json`). Because the `format` job runs on Linux, `PSUseCorrectCasing` checks command casing only for commands available in PowerShell on Linux and does not catch casing errors on Windows-only cmdlets (such as `Get-AppxPackage` and `New-SelfSignedCertificate` in `scripts/e2e-msix-test.ps1`)
- CI also lints Go (`golangci-lint`, `.golangci.yml`), workflows (`actionlint`), shell scripts (`shellcheck`), PowerShell (PSScriptAnalyzer, `PSScriptAnalyzerSettings.psd1`), the shell code `vfox activate` and `vfox env` print (`scripts/lint-printed-shell.sh`, which needs `shellcheck`, `zsh`, `fish`, `pwsh` with PSScriptAnalyzer, and `nu`), Lua (`lua-language-server --check`, `.luarc.json`), Markdown (`markdownlint-cli2`, `.markdownlint-cli2.yaml`; install the pinned release with `npm ci --prefix scripts/markdownlint`) and YAML outside the workflows (`yamllint --strict .`, `.yamllint.yaml`; install the pinned release with `pip install --require-hashes -r scripts/yamllint/requirements.txt` in a virtual environment), and type-checks the TypeScript and Vue of the docs site (`vue-tsc --noEmit`, `docs/tsconfig.json`; run `npm ci --prefix docs` and then `npm run --prefix docs docs:typecheck`) and runs its tests (Vitest; `npm run --prefix docs docs:test`). The `lint` job in `.github/workflows/ci.yml` shows the commands and the versions it pins
- CI checks that every source file starts with the Apache-2.0 license header (`license-eye header check`, settings in `.licenserc.yaml`; `.github/workflows/license.yml` shows the command). `license-eye header fix` adds a missing header to `.go`, `.sh`, `.lua`, `.yml`, `.yaml`, `.toml`, `.ts`, `.vue` and `.xml` files and to `.editorconfig` and `.gitignore`. In a `.go` file that starts with a `//go:build` line (such as `internal/env/registry_stub.go` and `registry_windows.go`) it puts the header above that line, so move the constraint back to line 1 by hand. It does not handle `.ps1` files: fix those with `addlicense -f .license.tpl`, which the workflow also runs as a check. It reports other types as unsupported (the shell, Fish and Zsh completions, `.gitattributes`, `.psd1`, `.iss`, `.mts`), so write their header by hand. Never run `header fix` on a `go.mod` without a header: it writes an XML comment and `go` can no longer read the file

## License

By contributing, you agree that your contributions will be licensed under its Apache 2.0 License.
