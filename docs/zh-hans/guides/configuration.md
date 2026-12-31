# 配置

`vfox` 允许你修改一些配置, 所有配置信息都存放在`$HOME/.vfox/config.yaml`文件中。

::: tip 注意
如果你是首次运行`vfox`, 则会自动创建一个 config.yaml 文件。它只包含 `plugin`、`registry` 和 `storage` 配置段的默认值，其他配置段会继续沿用默认值和[共享配置](./multi-user-sharing.md)。
:::

## 兼容版本文件 <Badge type="tip" text=">= 0.4.0" vertical="middle" />

插件 **支持** 读取其他版本管理器的配置文件, 例如: Nodejs 的`nvm`的`.nvmrc`文件, Java 的`SDKMAN`的`.sdkmanrc`文件等。

此能力**默认是开启的**。相关配置选项如下:

```yaml
legacyVersionFile:
  enable: true
  strategy: "specified" # 解析策略
```

- `enable`: 是否启用 legacy version file 解析功能
- `strategy`: 解析策略，详见下方策略选项说明

### 策略选项

`vfox` 支持以下三种解析策略：

- `latest_installed`: 使用最新安装的版本
- `latest_available`: 使用最新可用的版本
- `specified`: 使用 legacy file 中指定的版本（默认）

::: warning

1. 如果目录里同时存在`.vfox.toml`和其他版本管理器的配置文件(`.nvmrc`, `.sdkmanrc`等),
   `vfox` **优先加载**`.vfox.toml`文件.
2. 开启此功能可能会导致`vfox`刷新环境变量时略微变慢, **请根据自己的需求开启**。

:::

如果你想禁用此功能，可以使用命令：`vfox config legacyVersionFile.enable false`

### `.tool-versions`

`.tool-versions` 由 `vfox` 自己读取，不经过插件，上面的选项对它不起作用。

如果目录里有 `.tool-versions`，但没有 `.vfox.toml` 或 `vfox.toml`，`vfox` 第一次读取该目录时，会在旁边新建一个 `.vfox.toml`，写入相同的工具和版本。`vfox current` 这类只显示信息的命令也会这样做。`.tool-versions` 保持不变。

只复制恰好写有一个版本的行。写有多个版本的行（例如 `nodejs 22.0.0 20.0.0`）会被跳过。

::: warning
此后，`vfox` 不再读取该目录中的 `.tool-versions`。无论是你、同事、asdf 还是 mise 之后修改了 `.tool-versions`，都不会生效，除非你在 `.vfox.toml` 中做同样的修改，或者删除 `.vfox.toml`，让 `vfox` 重新复制一次。
:::

新建的 `.vfox.toml` 是普通的项目文件：可以提交它，也可以把它加入 `.gitignore`。如果不提交，每份检出的代码都会一直使用 `vfox` 在那里第一次读取 `.tool-versions` 时的版本。

## 代理设置

::: tip 注意
当前仅支持 http(s)代理协议
:::

**格式**: `http[s]://[username:password@]host:port`

```yaml
proxy:
  enable: false
  url: http://localhost:7890
```

## 存储路径

`vfox`默认将 SDK 缓存文件存储在`$HOME/.vfox/cache`目录下。

::: danger !!!
在配置之前， 请确保`vfox`有文件夹的写权限。⚠⚠⚠
:::

```yaml
storage:
  sdkPath: /tmp
```

`storage.sdkPath` 表示 SDK 的根目录。例如当 `sdkPath` 为 `/tmp` 时，Node.js 会安装到 `/tmp/nodejs/`。

`storage.sdkPath` 必须是绝对路径，无论通过 `vfox config storage.sdkPath` 设置，还是从 `config.yaml` 读取。相对路径会被拒绝并报错 `storage.sdkPath must be an absolute path`，开头的 `~` 也不会展开；请写出主目录的完整路径。留空则继续使用默认安装根目录。如果你自己的 `config.yaml` 中已经有相对路径，可以用 `vfox config --unset storage.sdkPath` 或 `vfox config storage.sdkPath /absolute/path` 修复；即使配置因此无法加载，这两个修改命令仍可使用。共享配置中的相对路径需要直接修改共享配置文件。

`vfox migrate <path>` 会把当前的安装根目录搬过去，并设置 `storage.sdkPath`。`vfox config storage.sdkPath` 只修改这项配置。

::: warning 兼容性说明
`v1.0.2` 到 `v1.0.7` 错误地将 `storage.sdkPath` 当成 shared root 使用，导致 SDK 被安装到 `sdkPath/cache/<sdk>`。

现在该行为已经修正，重新与 `v0.10.x` 保持一致。对于已经落在错误 `cache` 路径下的 SDK，`vfox` 仍会临时兼容；新安装会使用正确布局 `sdkPath/<sdk>`。

如果 `sdkPath/<sdk>` 和 `sdkPath/cache/<sdk>` 同时存在，`vfox` 会优先使用 `sdkPath/<sdk>`。
:::

## 插件注册表地址

`vfox`默认从[插件仓库](https://version-fox.github.io/vfox-plugins)检索插件。

如果你想要使用自己的索引仓库或第三方镜像仓库,可以按照以下方式配置:

```yaml
registry:
  address: "https://version-fox.github.io/vfox-plugins"
```

::: tip 可用镜像

- <https://gitee.com/version-fox/vfox-plugins/raw/main/plugins>
- <https://cdn.jsdelivr.net/gh/version-fox/vfox-plugins/plugins>
- <https://rawcdn.githack.com/version-fox/vfox-plugins/main/plugins>
  :::

插件清单由注册表提供。升级、下载清单中的 GitHub 归档 <Badge type="tip" text=">= 1.1.1" vertical="middle" />，以及下载插件返回的 GitHub SDK 归档 <Badge type="tip" text=">= 1.1.2" vertical="middle" /> 时，使用 GitHub 镜像。

```sh
vfox config registry.address https://rawcdn.githack.com/version-fox/vfox-plugins/main/plugins
vfox config github.baseUrl https://gh-proxy.org/https://github.com
```

只有 `https://github.com`、`http://github.com`，以及以 `/https://github.com` 或 `/http://github.com` 结尾的路径代理地址会将发布 API 重写为 `api.github.com`；仅替换域名的镜像（如 `https://kkgithub.com`）会原样用于发布 API，因此必须在自身域名下提供 GitHub API。

插件可以从 `RUNTIME.githubBaseUrl` 和 `RUNTIME.githubApiBaseUrl` 读取这两个地址（未设置 `github.baseUrl` 时分别为 `https://github.com` 和 `https://api.github.com`），因此自行构造 GitHub 请求的插件也可以使用镜像。vfox 不会改写插件自己发出的请求的 URL。 <Badge type="tip" text=">= 1.1.2" vertical="middle" />

如果设置了环境变量 `GITHUB_TOKEN`，插件通过 [HTTP 标准库](../plugins/library/http.md)访问 `https://api.github.com` 时，vfox 会带上该令牌，但绝不会把它发送到镜像。因此，当 `github.baseUrl` 指向镜像时，使用 `RUNTIME.githubApiBaseUrl` 的插件不会得到令牌。 <Badge type="tip" text=">= 1.1.2" vertical="middle" />

如果 `PreInstall` 返回的 `url` 以 `https://github.com/` 开头（无论是 SDK 本身还是附加包），`vfox install` 会从镜像下载；其他 URL 保持不变。插件返回的校验和仍然必须匹配，插件提供的 `Authorization`、`Proxy-Authorization` 和 `Cookie` 请求头不会发送给镜像，安装回执中保留原始 URL。如果镜像中没有该归档，错误信息会给出实际请求的 URL；取消设置 `github.baseUrl` 即可恢复从 GitHub 下载。 <Badge type="tip" text=">= 1.1.2" vertical="middle" />

如果 sudo 使用 root 的主目录，请为 root 配置镜像：`sudo vfox config github.baseUrl https://gh-proxy.org/https://github.com`。

::: warning
`github.baseUrl` 决定了 `vfox upgrade` 下载新版本二进制文件的地址，以及下载插件和插件在 GitHub 上的 SDK 归档的地址。如果注册表的 manifest 中包含 `sha256`，插件的 zip 文件会据此进行校验；`vfox upgrade` 会将归档文件的 SHA-256 与同一版本的 `checksums.txt` 进行比对，如果不一致，镜像源没有提供 `checksums.txt`，或者该文件中没有该归档文件的条目，则停止升级。但该文件同样来自这个镜像源，且只有安装了 [cosign](https://docs.sigstore.dev/cosign/system_config/installation/) 时才会验证其签名（参见 [Upgrade](../usage/core-commands.md#upgrade)）。同时支持 `http://` 和 `https://`，因此请只将其设置为你信任的镜像源。vfox 绝不会把 `GITHUB_TOKEN` 发送到镜像源，但插件可以读取该变量并发送到任何地方，因此也请只添加你信任的插件。如果插件没有返回校验和，SDK 归档不会被校验；如果在共享的 `config.yaml` 中设置了该值，它会对该 `VFOX_HOME` 的所有用户生效。
:::

## 缓存

`vfox` 默认缓存 `search` 命令的非空结果，以减少网络请求次数。默认缓存时间为 `12h`。空结果不缓存，带插件参数的 `search` 不使用缓存。如果插件目录是链接（无论由 `vfox add --link` 创建还是手动创建），对该插件的 `search` 也不使用缓存。 <Badge type="tip" text=">= 1.1.2" vertical="middle" />

::: warning 特殊值

- `-1`: 永不过期
- `0`: 不进行缓存

其他值必须带单位。如果配置文件里写的是 `3600` 这样不带单位的数字, vfox 会报错。
:::

```yaml
cache:
  availableHookDuration: 12h # s 秒, m 分钟, h 小时
```

::: tip 缓存文件路径
`$HOME/.vfox/plugin/<plugin-name>/.available.cache`

缓存键不包含 `RUNTIME.envType`。不要在不同 libc 环境之间复用此文件；在 glibc 与 musl 主机之间移动插件目录时，请先删除该缓存文件。
:::

不带插件参数的搜索才会写入缓存，并且只会在相关环境相同的时候被再次使用。相关环境包括插件用 `os.getenv` 读到的每个变量：插件文件加载时的读取，以及 `local getenv = os.getenv` 这种先取出函数再调用的读取，都算在内。另外还包括 `HTTP_PROXY`、`HTTPS_PROXY`、`NO_PROXY` 和对应的小写名字，因为在 vfox 自己没有配置代理时，内置 HTTP 客户端会按这些变量选路。未设置的变量和设成空字符串的变量不是同一种情况。缓存文件里只保存每个值的摘要，不保存值本身，所以环境里的令牌或代理密码不会写到磁盘上，文件也只有你自己可以读取。通过 shell 命令或其他不经过 `os.getenv` 的方式读取环境，不会计入缓存键；`RUNTIME.githubBaseUrl`、`RUNTIME.githubApiBaseUrl` 以及 vfox 在访问 GitHub API 时添加的 `GITHUB_TOKEN` 也不计入：修改 `github.baseUrl` 或该令牌之后，之前缓存的结果会一直使用到过期或缓存文件被删除为止。过期记录会被丢掉，同一组参数最多保留 8 个最近的环境结果。缓存文件如果读不出来，下一次成功的搜索会把它换掉，这次搜索仍然返回钩子给出的列表。

## Gitignore 设置 <Badge type="tip" text=">= 1.0.12" vertical="middle" />

当你执行 `vfox use <sdk>@<version> -p` (项目作用域) 时, `vfox` 会在项目根目录创建 `.vfox/` 目录, 并且默认会向项目已有的 `.gitignore` 中追加一行 `.vfox/` (如果项目没有 `.gitignore`, 则不会自动创建)。

如果你是通过 [全局 gitignore](https://git-scm.com/docs/gitignore) (`core.excludesfile`) 来管理 `.vfox/`, 不希望 `vfox` 修改项目的 `.gitignore`, 可以关闭此行为:

```yaml
gitignore:
  enable: true # 设置为 false 可关闭自动更新 .gitignore
```

通过命令关闭:

```shell
vfox config gitignore.enable false
```

## 诊断设置 <Badge type="tip" text=">= 1.1.0" vertical="middle" />

执行 `vfox use` 之后，`vfox` 会检查刚选中的版本，并把值得注意的情况打印出来，例如你拿到的 `node` 并不是刚选中的那个，因为 `PATH` 里更靠前的位置还有另一个 `node`。这些就是 [`vfox doctor`](../usage/core-commands.md#doctor) 的快速检查，它们不会让 `vfox use` 失败。另有一项检查 `scope.shadowed` 只在 `vfox use` 之后进行：当更近的作用域（例如项目的 `.vfox.toml`）选择了另一个版本时，它会提示你。 <Badge type="tip" text=">= 1.1.2" vertical="middle" />

```yaml
diagnostics:
  onUse: true # 设置为 false 可关闭 `vfox use` 之后的自动检查
  ignore: # 静音某些结果：<finding-id>[:<sdk>[@<version>]]
    - "sdk.drift:flutter@3.47.0"
    - "path.shadowed:nodejs"
```

通过命令关闭检查：

```shell
vfox config diagnostics.onUse false
```

## PATH 顺序设置 <Badge type="tip" text=">= 1.1.0" vertical="middle" />

`vfox` 会把自己的目录放到 `PATH` 的最前面，但可以让其他目录继续排在它们前面。对你在 `vfox` 之后才激活的 Python 虚拟环境，这正是想要的；对系统目录则不是：macOS 的 `path_helper` 会把系统目录挪到登录 shell 的最前面，Windows 的系统 `PATH` 排在 `vfox use -g` 写入的用户 `PATH` 之前；`pnpm setup` 也会往 shell 启动文件末尾追加一行，把 `$PNPM_HOME` 放到最前面。有了这样的目录在前面，不管 `vfox use` 怎么说，`node` 或 `java` 依然是系统（或 pnpm）的那一个。出现这种情况时 `vfox doctor` 会告诉你。`path.mode` 决定排在 `vfox` 目录之前的内容里哪些继续留在前面。

```yaml
path:
  mode: baseline # legacy | baseline | aggressive
  preserve: [] # 始终排在 vfox 目录之前的目录，例如 ["~/.cargo/bin"]
```

- `legacy`：第一个 `vfox` 目录之前的所有内容都继续排在它前面。这是 `vfox` 1.0.x 的行为。
- `baseline`（默认值）：只有在 `vfox activate` 运行**之后**才加入 `PATH` 的内容继续排在前面。`vfox` 激活时 `PATH` 里已经有的内容（比如上面说的系统目录）会排到 `vfox` 目录之后。`vfox activate` 会把当时的 `PATH` 记录在 `__VFOX_ORIG_PATH` 中。如果你依赖某个目录排在 `vfox` 之前，可以把它列入 `preserve`。
- `aggressive`：只有处于激活状态的虚拟环境 / conda 环境的目录，以及 `preserve` 中的目录继续排在前面。

处于激活状态的虚拟环境或 conda 环境的目录（`VIRTUAL_ENV`、`CONDA_PREFIX`）始终排在前面。

::: info 📌 从 vfox 1.0.x 升级
`vfox` 1.0.x 会让第一个 `vfox` 目录之前的所有内容继续排在它前面，`legacy` 就是这种做法。如果你依赖这一点，请执行 `vfox config path.mode legacy`。如果只有少数几个目录必须排在前面，请改为把它们列入 `path.preserve`。
:::

::: tip
修改设置后，shell 在下一次提示符出现时生效。`baseline` 还需要 `vfox activate` 在该 shell 启动时记录下来的 `PATH`；在升级 `vfox` 之前启动的 shell 里没有这份记录，会按 `legacy` 处理，重新打开终端即可。
:::

## 安全设置 <Badge type="tip" text=">= 1.1.2" vertical="middle" />

默认情况下，如果插件返回的下载链接没有提供校验和，`vfox` 会发出警告并继续安装。如果想拒绝任何来源缺少校验和的安装，可以启用 `security.requireChecksum`：

```yaml
security:
  requireChecksum: false # 设置为 true 以拒绝缺少校验和的安装
```

通过命令启用：

```shell
vfox config security.requireChecksum true
```

当 `security.requireChecksum` 为 `true` 时，如果主包或任意 `addition` 带有远程 URL 或本地文件路径却没有提供校验和，`vfox install`（包括 `--reinstall`、`--all`、`--as`，以及由 `vfox exec` 和 `vfox search` 触发的安装）会在下载任何文件之前拒绝该版本。没有 `url` 的项和指向目录的路径没有可校验的文件，不在此限制范围内。被拒绝的 `--reinstall` 会原样保留已安装的版本。

例外情况是插件从主包中取出、作为 `addition` 安装的文件。`vfox` 只有在主包解压之后才能检查它，所以没有校验和时，它会在下载之后才被拒绝，此时 `--reinstall` 会恢复原有的安装。

共享 `config.yaml` 中的设置对该 `VFOX_HOME` 的所有用户生效，除非用户自己的 `config.yaml` 声明了 `security` 配置段。插件自行发起的下载（例如在 `PreInstall` 中调用 `http` 或在 `PostInstall` 中下载）以及插件自行运行的安装程序不在 `vfox` 的控制范围内，不受此设置约束。

## 别名 <Badge type="tip" text=">= 1.1.0" vertical="middle" />

用 [`vfox alias`](../usage/core-commands.md#alias) 给已安装版本起的名字也保存在同一个文件里。它们只在命令行输入时解析，不会出现在 `.vfox.toml` 中。`vfox alias` 只修改 `aliases` 这一项，文件的其余部分保持原样，所以你没有设置的配置段会继续沿用共享配置。

```yaml
aliases:
  java:
    j17: 17.0.9-tem
    j21: 21.0.1-graal
```

## Config 命令

设置，查看配置

**用法**

```shell
vfox config [<key>] [<value>]

vfox config proxy.enable true
vfox config proxy.url http://localhost:7890
vfox config storage.sdkPath /tmp
vfox config path.mode legacy
```

`key`：配置项，以`.`分割。
`value`：不传为查看配置项的值。

`vfox config <key> <value>` 只修改你自己的 `config.yaml`，并且只改你指定的那一项：文件里的其他配置项和注释保持原样，你没有设置过的配置段也不会被写进去，所以它们会继续沿用默认值和共享配置。列表和表（`path.preserve`、`diagnostics.ignore`、`aliases`）不能用这种方式设置：请直接编辑文件，别名请使用 [`vfox alias`](../usage/core-commands.md#alias)。`legacyVersionFile.strategy` 和 `path.mode` 只接受本页列出的值，其他值会报错。

多个 `vfox` 命令可以同时修改同一个文件，例如在脚本里并行设置配置项或选择 SDK：每个命令都会等待其他命令完成，并保留它们的修改。为此 `vfox` 会留下锁文件：`$HOME/.vfox` 里的 `config.yaml.lock` 和 `.vfox.toml.lock`，以及项目里的 `.vfox/.vfox.toml.lock`。只为锁文件创建的 `.vfox` 目录自带 `.gitignore`，因此 Git 不会显示它。等待超过 30 秒的命令会失败，并指出锁文件的路径。在 Windows 上，替换或移除某个 SDK 全局版本的命令会在其他命令等待期间运行旧版本的 `EnvKeys` 钩子，所以钩子较慢的插件会让其他命令等待更久。

**选项**

- `-l, --list`：列出所有配置。
- `-un, --unset`：删除一个配置。这一项会从你的 `config.yaml` 中移除；如果它是所在配置段的最后一项，这个配置段也会一起移除。也可以整段移除（`vfox config --unset path`）。文件里本来就没有的配置项不会报错。

::: tip 共享配置
`vfox config` 只会修改你自己的 `config.yaml`。你的文件只要声明了 `path`、`diagnostics`、`proxy`、`gitignore`、`legacyVersionFile`、`cache` 或 `security` 配置段，它就会整段替换[共享配置](./multi-user-sharing.md)里的同名配置段：执行 `vfox config path.mode baseline` 之后，共享配置里的 `path.preserve` 对你不再生效。`vfox config --unset path` 会把这个配置段从你的文件里移除，共享配置的配置段就重新生效。`vfox config --unset proxy` 对共享的代理配置也是如此。
:::
