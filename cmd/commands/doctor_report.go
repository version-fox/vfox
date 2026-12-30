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

package commands

import (
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/version-fox/vfox/internal"
	"github.com/version-fox/vfox/internal/config"
	"github.com/version-fox/vfox/internal/env"
	"github.com/version-fox/vfox/internal/sdk"
	"github.com/version-fox/vfox/internal/shared/logger"
	"github.com/version-fox/vfox/internal/shared/util"
)

// reportEnvironment is what `vfox doctor --report` prints before the findings.
// People paste it into a public issue: it holds paths without the home
// directory, and of a proxy or a mirror only whether one is set.
type reportEnvironment struct {
	Vfox struct {
		Version string `json:"version"`
		Path    string `json:"path"`
	} `json:"vfox"`
	System struct {
		OS   string `json:"os"`
		Arch string `json:"arch"`
		Libc string `json:"libc,omitempty"`
	} `json:"system"`
	Shell struct {
		Name      string `json:"name,omitempty"`
		Activated bool   `json:"activated"`
	} `json:"shell"`
	UserRoot    string          `json:"userRoot"`
	SharedRoot  string          `json:"sharedRoot"`
	SdkRoot     string          `json:"sdkRoot"`
	ConfigFiles []string        `json:"configFiles"`
	PathMode    string          `json:"pathMode"`
	Proxy       string          `json:"proxy"`
	Registry    string          `json:"registry"`
	GitHub      string          `json:"github"`
	Plugins     []reportPlugin  `json:"plugins"`
	Current     []reportCurrent `json:"current"`
	Path        []string        `json:"path"`
}

type reportPlugin struct {
	Name    string `json:"name"`
	Version string `json:"version,omitempty"`
	Loads   bool   `json:"loads"`
}

type reportCurrent struct {
	SDK     string `json:"sdk"`
	Version string `json:"version"`
	Scope   string `json:"scope"`
}

// collectEnvironment only reads. It runs no plugin hook that the checks of
// doctor do not run too, and asks nothing of the network.
func collectEnvironment(manager *internal.Manager, redact *redactor) *reportEnvironment {
	runtimeEnv := manager.RuntimeEnvContext
	meta, userConfig := runtimeEnv.PathMeta, runtimeEnv.UserConfig

	e := &reportEnvironment{
		UserRoot:    redact.path(meta.User.Home),
		SharedRoot:  redact.path(meta.Shared.Root),
		SdkRoot:     redact.path(meta.Shared.Installs),
		ConfigFiles: []string{},
		PathMode:    userConfig.Path.EffectiveMode(),
		Proxy:       "not set",
		Registry:    "default",
		GitHub:      "default",
		Plugins:     []reportPlugin{},
		Current:     []reportCurrent{},
		Path:        []string{},
	}
	e.Vfox.Version = internal.RuntimeVersion
	e.Vfox.Path = redact.path(meta.Executable)
	e.System.OS, e.System.Arch, e.System.Libc = runtime.GOOS, runtime.GOARCH, internal.HostLibc()
	e.Shell.Name, e.Shell.Activated = os.Getenv(env.HookFlag), env.IsHookEnv()
	for _, file := range []string{meta.Shared.Config, meta.User.Config} {
		if shown := redact.path(file); util.FileExists(file) && !slices.Contains(e.ConfigFiles, shown) {
			e.ConfigFiles = append(e.ConfigFiles, shown)
		}
	}
	if userConfig.Proxy != nil && userConfig.Proxy.Enable && userConfig.Proxy.Url != "" {
		e.Proxy = "set"
	}
	if userConfig.Registry != nil && userConfig.Registry.Address != "" {
		e.Registry = "set"
	}
	if userConfig.GitHub != nil && userConfig.GitHub.BaseURL != "" {
		e.GitHub = "set"
	}

	chain, err := loadToolChain(manager, env.Global, env.Session, env.Project)
	if err != nil {
		logger.Debugf("Cannot tell which versions are in effect: %v\n", err)
		chain = env.NewVfoxTomlChain()
	}
	for _, added := range manager.AddedPlugins() {
		e.Plugins = append(e.Plugins, reportPlugin(added))
		if !added.Loads {
			continue
		}
		s, err := manager.LookupSdk(added.Name)
		if err != nil {
			continue
		}
		if _, scope, version, ok := resolveInstalledToolConfig(chain, s, s.Metadata().Name); ok {
			e.Current = append(e.Current, reportCurrent{SDK: added.Name, Version: string(version), Scope: strings.ToLower(scope.String())})
		}
	}
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		e.Path = append(e.Path, redact.path(dir))
	}
	return e
}

func (e *reportEnvironment) render(w io.Writer) error {
	system := e.System.OS + "/" + e.System.Arch
	if e.System.Libc != "" {
		system += " (" + e.System.Libc + ")"
	}
	shell := "not activated"
	if e.Shell.Activated {
		shell = e.Shell.Name + ", activated"
	}
	var plugins, current []string
	for _, p := range e.Plugins {
		if p.Loads {
			plugins = append(plugins, strings.TrimSpace(p.Name+" "+p.Version))
		} else {
			plugins = append(plugins, p.Name+" (does not load)")
		}
	}
	for _, c := range e.Current {
		current = append(current, fmt.Sprintf("%s %s (%s)", c.SDK, c.Version, c.Scope))
	}

	for _, item := range []struct {
		label  string
		values []string // one per line
	}{
		{"vfox", []string{strings.TrimSpace(e.Vfox.Version + "  " + e.Vfox.Path)}},
		{"system", []string{system}},
		{"shell", []string{shell}},
		{"user root", []string{e.UserRoot}},
		{"shared root", []string{e.SharedRoot}},
		{"sdk root", []string{e.SdkRoot}},
		{"config", e.ConfigFiles},
		{"path.mode", []string{e.PathMode}},
		{"proxy", []string{e.Proxy}},
		{"registry", []string{e.Registry}},
		{"github", []string{e.GitHub}},
		{"plugins", []string{strings.Join(plugins, ", ")}},
		{"current", []string{strings.Join(current, ", ")}},
		{"PATH", e.Path},
	} {
		if len(item.values) == 0 || len(item.values) == 1 && item.values[0] == "" {
			item.values = []string{"none"}
		}
		label := item.label
		for _, value := range item.values {
			if value == "" {
				value = "(empty entry)"
			}
			if _, err := fmt.Fprintf(w, "%-11s %s\n", label, value); err != nil {
				return err
			}
			label = ""
		}
	}
	_, err := fmt.Fprintln(w)
	return err
}

// redactor takes out of a text what a report must not show.
type redactor struct {
	homes     []string // spellings of the home directory
	addresses []string // of the proxy and the mirrors, longest first
}

// newRedactor knows the home directory and the proxies of the environment. The
// addresses of the config are added once it is loaded, see addConfig.
func newRedactor() *redactor {
	r := &redactor{}
	if home, err := os.UserHomeDir(); err == nil {
		r.addHome(home)
		// A path that vfox resolved names the directory a linked home leads to.
		if resolved, err := filepath.EvalSymlinks(home); err == nil {
			r.addHome(resolved)
		}
	}
	// Requests follow these when no proxy is configured, and so do the commands
	// that a hook runs.
	for _, name := range []string{"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY"} {
		r.addProxy(os.Getenv(name))
		r.addProxy(os.Getenv(strings.ToLower(name)))
	}
	r.sortAddresses()
	return r
}

func (r *redactor) addConfig(userConfig *config.Config) {
	if userConfig.Proxy != nil {
		r.addAddress(userConfig.Proxy.Url)
	}
	if userConfig.Registry != nil {
		r.addAddress(userConfig.Registry.Address)
	}
	if userConfig.GitHub != nil {
		r.addAddress(userConfig.GitHub.BaseURL)
	}
	r.sortAddresses()
}

func (r *redactor) sortAddresses() {
	slices.SortFunc(r.addresses, func(a, b string) int { return len(b) - len(a) })
}

func (r *redactor) addHome(home string) {
	home = filepath.Clean(home)
	if !filepath.IsAbs(home) || filepath.Dir(home) == home {
		return // every path would start with it
	}
	// A message can quote a path, which doubles the backslashes of Windows.
	for _, spelling := range []string{home, filepath.ToSlash(home), strings.ReplaceAll(home, `\`, `\\`)} {
		if !slices.Contains(r.homes, spelling) {
			r.homes = append(r.homes, spelling)
		}
	}
}

// addProxy adds a proxy of the environment, which can be written without a scheme.
func (r *redactor) addProxy(address string) {
	if address != "" && !strings.Contains(address, "://") {
		if strings.ContainsAny(address, ".:") {
			r.addresses = append(r.addresses, address)
		}
		address = "http://" + address
	}
	r.addAddress(address)
}

// addAddress takes the other ways an error of a request can name the address too:
// without the password, or only the host. A host without a dot or a port could be
// any word of a message.
func (r *redactor) addAddress(address string) {
	address = strings.TrimRight(strings.TrimSpace(address), "/")
	u, err := url.Parse(address)
	if address == "" || err == nil && u.Hostname() == "github.com" {
		return
	}
	r.addresses = append(r.addresses, address)
	if err != nil || u.Hostname() == "" {
		return
	}
	if password, ok := u.User.Password(); ok {
		for _, hidden := range []string{"xxxxx", "***"} { // url.URL.Redacted, url.Error
			r.addresses = append(r.addresses, strings.Replace(address, ":"+password+"@", ":"+hidden+"@", 1))
		}
	}
	for _, host := range []string{u.Host, u.Hostname()} {
		if strings.ContainsAny(host, ".:") {
			r.addresses = append(r.addresses, host)
		}
	}
}

// path shows a path with ~ for the home directory.
func (r *redactor) path(path string) string {
	for _, home := range r.homes {
		path = replaceDir(path, home, "~")
	}
	return path
}

// An error of the network names the address a proxy resolved to, and the server
// that was asked for it, which no setting holds.
var (
	proxyError = regexp.MustCompile(`(?:proxyconnect|socks connect) .*`)
	lookupHost = regexp.MustCompile(`(lookup )[^\s:]+`)
	// A connection through a proxy ends at the proxy, also after it was made.
	connection = regexp.MustCompile(`(?:dial|read|write) (?:tcp|udp)[46]? [^\s]+`)
	ipAddress  = regexp.MustCompile(`\[[0-9A-Fa-f:.]*:[0-9A-Fa-f:.]*(?:%[^\]\s]+)?\](?::\d+)?|\b\d{1,3}(?:\.\d{1,3}){3}(?::\d+)?\b`)
)

func hideIPs(s string) string { return ipAddress.ReplaceAllLiteralString(s, "[address]") }

// text shows a message without the home directory and the addresses.
func (r *redactor) text(s string) string {
	for _, address := range r.addresses {
		s = strings.ReplaceAll(s, address, "[address]")
	}
	s = proxyError.ReplaceAllStringFunc(s, func(message string) string {
		return hideIPs(lookupHost.ReplaceAllString(message, "${1}[address]"))
	})
	return r.path(connection.ReplaceAllStringFunc(s, hideIPs))
}

func (r *redactor) findings(findings []sdk.Finding) {
	for i := range findings {
		f := &findings[i]
		f.Message = r.text(f.Message)
		for j := range f.Hints {
			f.Hints[j] = r.text(f.Hints[j])
		}
		for j := range f.Fix {
			f.Fix[j] = r.text(f.Fix[j])
		}
		for key, value := range f.Detail {
			f.Detail[key] = r.text(value)
		}
	}
}

// replaceDir replaces dir wherever s names it or a path in it, but not in the
// name of another directory: /home/me is not in /home/me2. What stands before it
// does not count, since a text can join a path to a word, as -I/home/me/include
// does or a language written without spaces: a longer path that ends like dir,
// such as /mnt/home/me, is cut too. For the same reason only an ASCII letter goes
// on with the name.
func replaceDir(s, dir, replacement string) string {
	same := func(a, b string) bool { return a == b }
	if runtime.GOOS == "windows" {
		same = strings.EqualFold
	}
	goesOn := func(rest string) bool {
		// A full stop or a dash ends the path, or goes on with the name.
		rest = strings.TrimLeft(rest, ".-")
		return rest != "" && (rest[0] == '_' || rest[0] < utf8.RuneSelf && unicode.In(rune(rest[0]), unicode.Letter, unicode.Digit))
	}
	var out strings.Builder
	for i := 0; i < len(s); {
		end := i + len(dir)
		if end <= len(s) && same(s[i:end], dir) && !goesOn(s[end:]) {
			out.WriteString(replacement)
			i = end
			continue
		}
		_, size := utf8.DecodeRuneInString(s[i:])
		out.WriteString(s[i : i+size])
		i += size
	}
	return out.String()
}
