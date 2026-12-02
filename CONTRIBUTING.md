# Contributing to vfox

We love your input! We want to make contributing to this project as easy and transparent as possible, whether it's:

- Reporting a bug
- Discussing the current state of the code
- Submitting a fix
- Proposing new features
- Becoming a maintainer

## We Develop with Github

We use github to host code, to track issues and feature requests, as well as accept pull requests.

## We Use [Github Flow](https://guides.github.com/introduction/flow/index.html), So All Code Changes Happen Through Pull Requests

Pull requests are the best way to propose changes to the codebase. We actively welcome your pull requests:

1. Fork the repo and create your branch from `master`.
2. If you've added code that should be tested, add tests.
3. Ensure the test suite passes.
5. Make sure your coding style remains consistent
6. Issue that pull request!

## Any contributions you make will be under the Apache 2.0 Software License

In short, when you submit code changes, your submissions are understood to be under the same [Apache 2.0 License](./LICENSE) that covers the project. Feel free to contact the maintainers if that's a concern.

## Report bugs using Github's [issues](https://github.com/briandk/transcriptase-atom/issues)

We use GitHub issues to track public bugs. Report a bug by [opening a new issue](https://github.com/briandk/transcriptase-atom/issues); it's that easy!


## Use a Consistent Coding Style

* We follow the coding style suggested by the Go community. That's [Effective Go](https://golang.org/doc/effective_go.html) and the [Go Code Review Comments](https://github.com/golang/go/wiki/CodeReviewComments).
* You can try running `go fmt` and `go vet` for style unification
* CI checks the formatting of Go (`gofmt -l .`), Lua (`stylua --check .`, settings in `stylua.toml`), shell scripts (`shfmt -d install.sh scripts/*.sh completions/bash_autocomplete`, settings in `.editorconfig`), the Fish completion (`fish_indent --check completions/vfox.fish`), the Zsh completion (`shuck format --check --dialect zsh completions/zsh_autocomplete` and `zsh -n completions/zsh_autocomplete`) and text files (`editorconfig-checker`, settings in `.editorconfig` and `.editorconfig-checker.json`)
* CI also lints Go (`golangci-lint`, `.golangci.yml`), workflows (`actionlint`), shell scripts (`shellcheck`), PowerShell (PSScriptAnalyzer, `PSScriptAnalyzerSettings.psd1`) and Lua (`lua-language-server --check`, `.luarc.json`). The `lint` job in `.github/workflows/ci.yml` shows the commands and the versions it pins
* CI checks that every source file starts with the Apache-2.0 license header (`license-eye header check`, settings in `.licenserc.yaml`; `license-eye header fix` adds missing headers). PowerShell files are checked with `addlicense -check -f .license.tpl` instead. `.github/workflows/license.yml` shows both commands

## License

By contributing, you agree that your contributions will be licensed under its Apache 2.0 License.
