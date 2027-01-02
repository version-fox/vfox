/*
 *    Copyright 2026 Han Li and contributors
 *
 *    Licensed under the Apache License, Version 2.0 (the "License");
 *    you may not use this file except in compliance with the License.
 *    You may obtain a copy of the License at
 *
 *      http://www.apache.org/licenses/LICENSE-2.0
 *
 *    Unless required by applicable law or agreed to in writing, software
 *    distributed under the License is distributed on an "AS IS" BASIS,
 *    WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 *    See the License for the specific language governing permissions and
 *    limitations under the License.
 */

package http

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	lua "github.com/yuin/gopher-lua"

	"github.com/version-fox/vfox/internal/config"
	"github.com/version-fox/vfox/internal/plugin/luai/codec"
	"github.com/version-fox/vfox/internal/shared/util"
)

const (
	githubAPIHost = "api.github.com"
	githubToken   = "GITHUB_TOKEN"
)

type Module struct {
	proxy          *config.Proxy
	client         *http.Client
	downloadClient *http.Client
	output         io.Writer
	// retryWait is the first pause of a call that sets retries and no retry_wait.
	retryWait time.Duration
	getenv    Getenv
}

// Options customize a single VM's HTTP module without replacing its Lua API.
type Options struct {
	// WrapTransport runs synchronously on the invoking Lua thread.
	WrapTransport func(http.RoundTripper) http.RoundTripper
	Output        io.Writer
	Getenv        Getenv
}

// Getenv replaces os.Getenv, which GITHUB_TOKEN is read with.
type Getenv func(string) string

type requestStateKey struct{}

// RequestState identifies the invoking Lua thread for synchronous transports,
// including requests made inside a coroutine.
func RequestState(req *http.Request) *lua.LState {
	state, _ := req.Context().Value(requestStateKey{}).(*lua.LState)
	return state
}

func requestContext(L *lua.LState) context.Context {
	ctx := L.Context()
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, requestStateKey{}, L)
}

// Get performs a http get request
// @param url string
// @param headers table
// @param retries number of requests that may follow a failed one, 0 by default
// @param retry_wait seconds before the first of them, plugin.http.retryWait by default
// @return resp table
// @return err string
// local http = require("http")
//
//	http.get({
//	    url = "https://httpbin.org/json"
//	}) return (response, error)
//
//	response : {
//	    body = "",
//	    status_code = 200,
//	    headers = table,
//	    attempts = 1
//	}
func (m *Module) Get(L *lua.LState) int {
	return m.request(L, http.MethodGet)
}

// Head performs a http head request. It takes and returns what Get does,
// without the body.
func (m *Module) Head(L *lua.LState) int {
	return m.request(L, http.MethodHead)
}

func (m *Module) request(L *lua.LState, method string) int {
	fail := func(err error) int {
		L.Push(lua.LNil)
		L.Push(lua.LString(err.Error()))
		return 2
	}
	param := L.CheckTable(1)
	req, err := m.newRequest(L, method, param)
	if err != nil {
		return fail(err)
	}
	retry, err := m.retry(param)
	if err != nil {
		return fail(err)
	}

	var resp *http.Response
	var body []byte
	attempts, gaveUp := retry.Do(req.Context(), func() *util.TransientFailure {
		if resp, err = m.do(m.client, req); err != nil {
			failure := util.TransientError(err)
			err = util.RedactError(err)
			return failure
		}
		defer resp.Body.Close()
		var content bytes.Buffer
		failure, copyErr := util.CopyBody(&content, resp.Body)
		if copyErr != nil {
			err = copyErr
			return failure
		}
		body = content.Bytes()
		return util.TransientStatus(resp)
	})
	var tooLong *util.RetryAfterError
	if err != nil {
		if errors.As(gaveUp, &tooLong) {
			err = fmt.Errorf("%w; %w", err, gaveUp)
		}
		return fail(err)
	}
	// A response whose Retry-After is too long is still the last response.
	if gaveUp != nil && !errors.As(gaveUp, &tooLong) {
		return fail(gaveUp)
	}

	headers := L.NewTable()
	for k, v := range resp.Header {
		if len(v) > 0 {
			headers.RawSetString(k, lua.LString(v[0]))
		}
	}
	result := L.NewTable()
	if method != http.MethodHead {
		L.SetField(result, "body", lua.LString(body))
	}
	L.SetField(result, "status_code", lua.LNumber(resp.StatusCode))
	L.SetField(result, "headers", headers)
	L.SetField(result, "content_length", lua.LNumber(resp.ContentLength))
	L.SetField(result, "attempts", lua.LNumber(attempts))
	L.Push(result)
	return 1
}

// do sends req. A request to the GitHub API gets the user's GITHUB_TOKEN, and is
// repeated once without it if GitHub does not accept the token.
func (m *Module) do(client *http.Client, req *http.Request) (*http.Response, error) {
	token := strings.TrimSpace(m.getenv(githubToken))
	_, authorized := req.Header["Authorization"]
	if token == "" || authorized || !isGitHubAPI(req.URL) || (req.Host != "" && !strings.EqualFold(req.Host, req.URL.Host)) {
		return doWithHostProxyFix(client, req)
	}
	withToken := req.Clone(req.Context())
	withToken.Header.Set("Authorization", "Bearer "+token)
	resp, err := client.Do(withToken)
	// After a redirect to another host the token is gone from the request, and
	// the status is not GitHub's answer to it.
	if err != nil || resp.StatusCode != http.StatusUnauthorized || !isGitHubAPI(resp.Request.URL) {
		return resp, err
	}
	_ = resp.Body.Close() // Only the answer to the second request is used.
	return doWithHostProxyFix(client, req)
}

// isGitHubAPI reports whether a request for u goes to GitHub itself, encrypted.
// A mirror, also one that has the API in its path, must never get the token.
func isGitHubAPI(u *url.URL) bool {
	return u.Scheme == "https" && u.User == nil && (u.Host == githubAPIHost || u.Host == githubAPIHost+":443")
}

// newRequest builds the request that the table of a call describes.
func (m *Module) newRequest(L *lua.LState, method string, param *lua.LTable) (*http.Request, error) {
	urlStr := param.RawGetString("url")
	if urlStr == lua.LNil {
		return nil, errors.New("url is required")
	}
	req, err := http.NewRequestWithContext(requestContext(L), method, urlStr.String(), nil)
	if err != nil {
		return nil, util.RedactError(err)
	}
	if table, ok := param.RawGetString("headers").(*lua.LTable); ok {
		var headerErr error
		table.ForEach(func(key lua.LValue, value lua.LValue) {
			if headerErr != nil {
				return
			}
			k := key.String()
			v := value.String()
			if strings.EqualFold(k, "Host") {
				if err := util.ValidateHostHeader(v); err != nil {
					headerErr = err
					return
				}
				req.Host = v
				return
			}
			req.Header.Add(k, v)
		})
		if headerErr != nil {
			return nil, headerErr
		}
	}
	m.ensureUserAgent(L, req)
	return req, nil
}

// retry reads retries and retry_wait from the table of a call. Only a call that
// asks for retries is repeated: a hook can run for every shell prompt, so a user
// setting must not make it wait.
func (m *Module) retry(param *lua.LTable) (util.Retry, error) {
	retry := util.Retry{Wait: m.retryWait}
	if value := param.RawGetString("retries"); value != lua.LNil {
		n, ok := value.(lua.LNumber)
		if !ok || n < 0 || n > math.MaxInt32 || float64(n) != math.Trunc(float64(n)) {
			return retry, fmt.Errorf("retries must be a whole number from 0 to %d", math.MaxInt32)
		}
		retry.Retries = int(n)
	}
	if value := param.RawGetString("retry_wait"); value != lua.LNil {
		n, ok := value.(lua.LNumber)
		if !ok || !(n >= 0) { // also NaN
			return retry, errors.New("retry_wait must be a number of seconds that is not negative")
		}
		retry.Wait = time.Duration(min(float64(n), util.MaxRetryWait.Seconds()) * float64(time.Second))
	}
	return retry, nil
}

// DownloadFile performs a http get request to write stream to a file.
// @param url string
// @param headers table
// @param retries, retry_wait as for Get
// @return err string
// local http = require("http")
//
//		http.download_file({
//		    url = "http://ip.jsontest.com/"
//	     headers = {}
//		}, "/usr/path/file/") return error
func (m *Module) DownloadFile(L *lua.LState) int {
	fail := func(err error) int {
		L.Push(lua.LString(err.Error()))
		return 1
	}
	param := L.CheckTable(1)
	fp := L.CheckString(2)
	if fp == "" {
		return fail(errors.New("filepath is required"))
	}
	req, err := m.newRequest(L, http.MethodGet, param)
	if err != nil {
		return fail(err)
	}
	util.KeepContentEncoding(req)
	retry, err := m.retry(param)
	if err != nil {
		return fail(err)
	}
	_, gaveUp := retry.Do(req.Context(), func() (failure *util.TransientFailure) {
		failure, err = m.downloadOnce(req, param.RawGetString("url").String(), fp)
		return failure
	})
	if err != nil && gaveUp != nil {
		err = fmt.Errorf("%w; %w", err, gaveUp)
	}
	if err != nil {
		return fail(err)
	}
	return 0
}

// downloadOnce makes one request and writes the body to the file fp. The
// failure is set if another one may succeed.
func (m *Module) downloadOnce(req *http.Request, sourceURL, fp string) (*util.TransientFailure, error) {
	resp, err := m.do(m.downloadClient, req)
	if err != nil {
		return util.TransientError(err), util.RedactError(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil, errors.New("file not found")
	}
	if err := util.UnexpectedStatusError(resp, sourceURL); err != nil {
		return util.TransientStatus(resp), err
	}
	out, err := os.Create(fp)
	if err != nil {
		return nil, err
	}
	// Only for the error paths: the success path closes it and checks the error.
	defer func() { _ = out.Close() }()

	desc := "Downloading..."
	if name := path.Base(req.URL.Path); filepath.Ext(name) != "" {
		desc = name
	}

	bar := util.NewDownloadBar(m.output, resp.ContentLength, desc)
	// The bar only draws on the terminal.
	defer func() { _ = bar.Close() }()
	if failure, err := util.CopyBody(io.MultiWriter(out, bar), resp.Body); err != nil {
		return failure, err
	}
	return nil, out.Close()
}

func (m *Module) luaMap() map[string]lua.LGFunction {
	return map[string]lua.LGFunction{
		"get":           m.Get,
		"head":          m.Head,
		"download_file": m.DownloadFile,
	}
}

func newModule(proxy *config.Proxy, settings *config.HTTP) *Module {
	requestTimeout, downloadTimeout := settings.Timeouts()
	_, retryWait := settings.Retry()
	// Keep the standard transport defaults (including TLS handshake timeout)
	// when using an explicit proxy as well as for direct requests.
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.DialContext = (&net.Dialer{
		Timeout:   requestTimeout,
		KeepAlive: 30 * time.Second,
	}).DialContext
	transport.ResponseHeaderTimeout = requestTimeout
	util.KeepProxyStatus(transport)
	if proxy != nil && proxy.Enable {
		if uri, err := url.Parse(proxy.Url); err == nil {
			transport.Proxy = http.ProxyURL(uri)
		}
	}
	return &Module{
		output:    os.Stderr,
		getenv:    os.Getenv,
		proxy:     proxy,
		retryWait: retryWait,
		client:    &http.Client{Transport: transport, Timeout: requestTimeout},
		// Downloads need a larger total budget, while retaining the connection
		// and response-header deadlines so an unresponsive server fails promptly.
		downloadClient: &http.Client{Transport: transport, Timeout: downloadTimeout},
	}
}

func doWithHostProxyFix(client *http.Client, req *http.Request) (*http.Response, error) {
	if req.Host != "" && req.URL != nil && req.URL.Scheme == "http" && !strings.EqualFold(req.Host, req.URL.Host) {
		if tr, ok := client.Transport.(*http.Transport); ok && tr.Proxy != nil {
			if proxyURL, err := tr.Proxy(req); err == nil && proxyURL != nil && (proxyURL.Scheme == "http" || proxyURL.Scheme == "https") {
				proxyClient := &http.Client{
					Transport:     util.WithHostOverrideProxyFix(tr),
					Timeout:       client.Timeout,
					CheckRedirect: client.CheckRedirect,
					Jar:           client.Jar,
				}
				return proxyClient.Do(req)
			}
		}
	}
	return client.Do(req)
}

func createModule(proxy *config.Proxy, settings *config.HTTP, options Options) lua.LGFunction {
	return func(L *lua.LState) int {
		m := newModule(proxy, settings)
		if options.WrapTransport != nil {
			transport := options.WrapTransport(util.WithHostOverrideProxyFix(m.client.Transport))
			m.client.Transport = transport
			m.downloadClient.Transport = transport
		}
		if options.Output != nil {
			m.output = options.Output
		}
		if options.Getenv != nil {
			m.getenv = options.Getenv
		}
		t := L.NewTable()
		L.SetFuncs(t, m.luaMap())
		L.Push(t)
		return 1
	}
}

func (m *Module) ensureUserAgent(L *lua.LState, req *http.Request) {
	if req.Header.Get("User-Agent") == "" {
		navigatorValue := L.GetGlobal(codec.NavigatorObjKey)
		if navigatorValue != lua.LNil {
			var navigator codec.Navigator
			err := codec.Unmarshal(navigatorValue, &navigator)
			if err == nil {
				req.Header.Set("User-Agent", navigator.UserAgent)
			}
		}
	}
}

func Preload(L *lua.LState, proxy *config.Proxy, settings *config.HTTP) {
	PreloadWithOptions(L, proxy, settings, Options{})
}

func PreloadWithOptions(L *lua.LState, proxy *config.Proxy, settings *config.HTTP, options Options) {
	L.PreloadModule("http", createModule(proxy, settings, options))
}
