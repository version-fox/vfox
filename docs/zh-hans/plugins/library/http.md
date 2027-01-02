# Http 标准库

`vfox`提供了一个简单的 http 能力，当前支持`Get`、`Head`两种请求类型，以及文件下载。

GET 和 HEAD 请求默认总超时为 30 秒，包含响应体读取。文件下载默认使用独立的 30 分钟总超时。两者的连接超时和等待响应头超时均使用 `plugin.http.timeout`，配置代理时同样生效。TLS 握手另有 10 秒的上限，调大 `plugin.http.timeout` 不会延长它：握手更慢时，请求会以 `net/http: TLS handshake timeout` 失败。超时通过现有的 Lua 错误返回值返回。 <Badge type="tip" text=">= 1.0.12" vertical="middle" />

可在 `config.yaml` 中覆盖：

```yaml
plugin:
  http:
    timeout: 60s
    downloadTimeout: 45m
```

也可以使用命令行修改：

```shell
vfox config plugin.http.timeout 60s
vfox config plugin.http.downloadTimeout 45m
```

时长支持 `ms`、`s`、`m`、`h` 等单位。未设置的字段或 `0s` 会继承共享配置的对应值，再分别回退到 30 秒和 30 分钟；零值不会禁用超时保护。负数和无效时长会报错。使用 `vfox config --unset plugin.http.timeout` 可恢复该字段的继承行为。

在 `headers` 中设置 `Host`（不区分大小写）会覆盖 `http.get`、`http.head` 和 `http.download_file` 请求的 `Host` 请求头；无效值会返回错误。 <Badge type="tip" text=">= 1.1.2" vertical="middle" />

**重试** <Badge type="tip" text=">= 1.1.2" vertical="middle" />

默认情况下每个请求只发送一次。网络不稳定时，用户可以让 `vfox` 重试 `PreInstall` 返回的压缩包的下载：

```yaml
plugin:
  http:
    retries: 3
    retryWait: 2s
```

`retries`（默认 `0`）是请求失败后最多再请求的次数。`retryWait`（默认 `1s`）是第一次重试前的等待时间，之后每次加倍。两者与超时设置一样会继承共享配置，因此 `retries: 0` 不能关闭共享配置中的值。负数会报错。

会重试的情况有：连接错误、超时、传输中断，以及服务器或代理返回的状态码 408、429、500、502、503 和 504；其他错误（例如 404）不会重试。传输中断后，如果服务器支持，`vfox` 只请求文件剩余的部分：响应需要包含 `Accept-Ranges: bytes`、`Content-Length`，以及强 `ETag`（没有 `ETag` 时为 `Last-Modified`）。其他情况下，重试会从头下载文件。如果续传的文件与校验和不匹配，`vfox` 会先重新下载整个文件一次，仍不匹配才报错。如果服务器返回的 `Retry-After` 比等待时间更长，`vfox` 会按它等待。等待时间不会超过 60 秒：`Retry-After` 更长时，下载会立即失败。每次等待前，`vfox` 会在 stderr 输出一行提示。

`plugin.http.retries` 对插件自己的请求不生效。只有调用时设置了 `retries` 才会重试，适用的失败情况和等待规则与上面相同：

```lua
local resp, err = http.get({
    url = "https://example.com/index.json",
    retries = 3,    -- 可选，默认 0
    retry_wait = 2, -- 可选，单位为秒，默认为 plugin.http.retryWait
})
--- resp 是最后一次响应；resp.attempts 是实际请求的次数
```

`http.head` 和 `http.download_file` 也支持这两个字段；`http.download_file` 不返回 `attempts`。重试时不会输出提示。超时对每次请求单独计算，因此带重试的调用耗时可能是原来的数倍，不要在 `EnvKeys` 等必须快速完成的 hook 中使用。`vfox` 1.1.1 及更早版本会忽略这些字段，也不会设置 `attempts`。

**GitHub API** <Badge type="tip" text=">= 1.1.2" vertical="middle" />

不带令牌访问 `https://api.github.com` 时，GitHub 限制每小时 60 次请求。如果用户设置了环境变量 `GITHUB_TOKEN`，`http.get`、`http.head` 和 `http.download_file` 会以 `Authorization: Bearer <token>` 的形式把它发送到该地址，从而提高限额。插件无需做任何处理。

- 令牌只会发送到 `https://api.github.com`，不会发送到镜像、`github.com` 或 GitHub 重定向到的其他主机。
- 如果调用自己设置了 `Authorization` 请求头，则使用该请求头，不会添加令牌。
- 如果调用设置了与 URL 主机不同的 `Host` 请求头（包括 `api.github.com:443`），则不会添加令牌。
- 如果 GitHub 对令牌返回 401，请求会去掉令牌再发送一次。`resp.attempts` 不计入这一次。

**使用**

```lua
local http = require("http")
--- get 请求, 不要用此请求进行文件下载!!!
local resp, err = http.get({
    url = "https://httpbin.org/json",
    headers = {
      ['Accept'] = "application/json"
    }
})
--- 返回参数
assert(err == nil, err)
assert(resp.status_code == 200)
assert(resp.headers['Content-Type'] == 'application/json')
assert(resp.body == 'xxxxxxxx')

--- head 请求
resp, err = http.head({
    url = "https://httpbin.org/json",
    headers = {
      ['Accept'] = "application/json"
    }
})
assert(err == nil, err)
assert(resp.status_code == 200)
assert(resp.content_length ~= 0)

--- 下载文件, vfox >= 0.4.0
err = http.download_file({
    url = "https://version-fox.github.io/vfox-plugins/index.json",
    headers = {}
}, "/usr/local/file")
assert(err == nil, err)

```

`http.get` 和 `http.head` 在请求本身失败时（例如 DNS、连接、TLS 或超时错误）返回 `nil, err`。404 或 503 仍然是正常响应，此时 `err == nil`，所以使用 `resp.body` 之前要先检查 `resp.status_code`。`http.download_file` 对 200 以外的任何状态都返回错误字符串（404 为 `file not found`），且该响应不会创建文件。下载中断时，已接收的部分会留在文件中。设置了 `retries` 时，即使之后的重试因状态码失败，这部分内容也可能保留，因此出错后不要使用该文件。
