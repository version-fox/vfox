# HTTP Library

`vfox` provides a simple HTTP library, currently supporting only GET and HEAD requests and download file. In the Lua script, you can
use `require("http")` to access it. For example:

GET and HEAD requests default to a 30-second total timeout, including reading the response body. File downloads default to a separate 30-minute total timeout. The connection and response-header timeouts use `plugin.http.timeout` for both types of request, including when a proxy is configured. The TLS handshake has its own limit of 10 seconds, which a larger `plugin.http.timeout` does not extend: a slower handshake fails with `net/http: TLS handshake timeout`. Timeouts are returned through the existing Lua error return value. <Badge type="tip" text=">= 1.0.12" vertical="middle" />

Override these settings in `config.yaml`:

```yaml
plugin:
  http:
    timeout: 60s
    downloadTimeout: 45m
```

Or use the CLI:

```shell
vfox config plugin.http.timeout 60s
vfox config plugin.http.downloadTimeout 45m
```

Values use duration units such as `ms`, `s`, `m`, or `h`. Omitted fields and `0s` inherit the corresponding shared configuration value, falling back to 30 seconds and 30 minutes respectively. Zero does not disable timeout protection. Negative and invalid durations are rejected. `vfox config --unset plugin.http.timeout` restores inheritance for that setting.

Setting a `Host` entry in `headers` (case-insensitive) overrides the request `Host` header for `http.get`, `http.head`, and `http.download_file`; invalid host values return an error. <Badge type="tip" text=">= 1.1.2" vertical="middle" />

**Retries** <Badge type="tip" text=">= 1.1.2" vertical="middle" />

By default every request is made once. A user on an unreliable connection can let `vfox` repeat the download of the archive that `PreInstall` returns:

```yaml
plugin:
  http:
    retries: 3
    retryWait: 2s
```

`retries` (default `0`) is how many more requests may follow a failed one. `retryWait` (default `1s`) is the wait before the first of them, and it doubles each time. Both are inherited from the shared configuration like the timeouts, so `retries: 0` does not turn off a shared value. Negative values are rejected.

Connection errors, timeouts, transfers that break off and the statuses 408, 429, 500, 502, 503 and 504, from the server or from a proxy, are retried; other errors, such as a 404, are not. After a transfer that breaks off, `vfox` asks only for the rest of the file if the server supports it: its response needs `Accept-Ranges: bytes`, a `Content-Length` and a strong `ETag` or, without an `ETag`, a `Last-Modified`. In all other cases the retry starts the file from the beginning. If a resumed file does not match its checksum, `vfox` downloads all of it once more before it reports the error. If the server sends a `Retry-After` that is longer than the wait, `vfox` waits that long instead. It never waits more than 60 seconds: a longer `Retry-After` makes the download fail at once. `vfox` prints a line on stderr before each wait.

`plugin.http.retries` does not apply to the requests of a plugin. Those are only repeated if the call sets `retries`, for the same failures and with the same waits:

```lua
local resp, err = http.get({
    url = "https://example.com/index.json",
    retries = 3,    -- optional, default 0
    retry_wait = 2, -- optional, in seconds, default plugin.http.retryWait
})
--- resp is the last response; resp.attempts is the number of requests made
```

`http.head` and `http.download_file` take the same two fields; `http.download_file` returns no `attempts`. Nothing is printed. The timeouts apply to each request on its own, so a call with retries can take several times as long. Do not use them in hooks that must be fast, such as `EnvKeys`. `vfox` 1.1.1 and earlier ignore the fields and do not set `attempts`.

**GitHub API** <Badge type="tip" text=">= 1.1.2" vertical="middle" />

GitHub limits requests to `https://api.github.com` without a token to 60 an hour. If the user has set the environment variable `GITHUB_TOKEN`, `http.get`, `http.head` and `http.download_file` send it to that address as `Authorization: Bearer <token>`, which raises the limit. The plugin does nothing for it.

- The token goes to `https://api.github.com` only, never to a mirror, to `github.com` or to a host that GitHub redirects to.
- A call that sets an `Authorization` header keeps its own and gets no token.
- A call that sets a `Host` header different from the URL host (including `api.github.com:443`) gets no token.
- If GitHub answers 401 to the token, the request is repeated once without it. `resp.attempts` does not count this.

**Usage**

```lua
local http = require("http")
--- get request, do not use this request to download files!!!
local resp, err = http.get({
    url = "https://httpbin.org/json",
    headers = {
      ['Accept'] = "application/json"
    }
})
--- return parameters
assert(err == nil, err)
assert(resp.status_code == 200)
assert(resp.headers['Content-Type'] == 'application/json')
assert(resp.body == 'xxxxx')

--- head request
resp, err = http.head({
    url = "https://httpbin.org/json",
    headers = {
      ['Accept'] = "application/json"
    }
})
assert(err == nil, err)
assert(resp.status_code == 200)
assert(resp.content_length ~= 0)

--- Download file, vfox >= 0.4.0
err = http.download_file({
    url = "https://version-fox.github.io/vfox-plugins/index.json",
    headers = {}
}, "/usr/local/file")
assert(err == nil, err)

```

`http.get` and `http.head` return `nil, err` when the request itself fails, for example on a DNS, connection, TLS or timeout error. A 404 or 503 is still a response, with `err == nil`, so check `resp.status_code` before you use `resp.body`. `http.download_file` returns an error string for any status other than 200 (`file not found` for 404), and that response creates no file. A download that breaks off leaves the part it received. With `retries`, that part can also remain when a later attempt fails with a status, so do not use the file after an error.
