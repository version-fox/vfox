/*
 *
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
 *
 */

package plugin

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	lua "github.com/yuin/gopher-lua"

	"github.com/version-fox/vfox/internal/config"
	"github.com/version-fox/vfox/internal/env"
	"github.com/version-fox/vfox/internal/plugin/luai"
	"github.com/version-fox/vfox/internal/plugin/luai/codec"
	"github.com/version-fox/vfox/internal/plugin/luai/module"
	"github.com/version-fox/vfox/internal/shared/logger"
	"github.com/version-fox/vfox/internal/shared/util"
)

type LuaPlugin struct {
	vm        *luai.LuaVM
	pluginObj *lua.LTable
	// deferred holds the files of the hooks that have not run yet, and broken
	// the errors of those that then failed to, both by hook name. See
	// runDeferredHook.
	deferred     map[string]string
	broken       map[string]error
	development  bool
	availableEnv []string
	// loadEnv is every os.getenv name read while the plugin chunk loads.
	// callEnv is the recorder for the Available call in progress; nil otherwise.
	// recordLoad is set only until that chunk returns.
	loadEnv    map[string]struct{}
	callEnv    map[string]struct{}
	recordLoad bool
}

// HasFunction reports whether the plugin has the hook. A hook whose file failed
// to run counts, so that calling it says why.
func (l *LuaPlugin) HasFunction(name string) bool {
	l.runDeferredHook(name)
	if l.broken[name] != nil {
		return true
	}
	_, ok := l.pluginObj.RawGetString(name).(*lua.LFunction)
	return ok
}

// runDeferredHook runs the file of a hook marked MayBeField the first time the
// hook is asked for. Running it while the plugin loads would change a plugin that
// has a module of its own by that name: the module would run whether or not the
// plugin requires it, and before RUNTIME and the other globals are set. As
// require does, this passes the file its name.
func (l *LuaPlugin) runDeferredHook(name string) {
	path, ok := l.deferred[name]
	if !ok {
		return
	}
	delete(l.deferred, name)
	own := l.pluginObj.RawGetString(name)
	L := l.vm.Instance
	chunk, err := L.LoadFile(path)
	if err == nil {
		L.Push(chunk)
		L.Push(lua.LString(HookFuncMap[name].Filename))
		err = L.PCall(1, 0, nil)
	}
	if err == nil {
		return
	}
	err = fmt.Errorf("failed to load [%s] hook function: %w", name, err)
	// A file that fails and leaves what PLUGIN already had under the name is not
	// what defines it. Otherwise it was meant to be the hook, which then must not
	// run half defined, and calling it reports the error.
	if own != lua.LNil && l.pluginObj.RawGetString(name) == own {
		logger.Debugf("%v\n", err)
		return
	}
	l.broken[name] = err
}

func (l *LuaPlugin) Close() {
	l.vm.Close()
}

func (l *LuaPlugin) Available(ctx *AvailableHookCtx) ([]*AvailableHookResultItem, error) {
	L := l.vm.Instance
	ctxTable, err := codec.Marshal(L, ctx)
	if err != nil {
		return nil, err
	}
	l.beginCallTrace()
	defer l.endCallTrace()
	table, err := l.CallFunction("Available", ctxTable)
	if err != nil {
		return nil, err
	}
	if table == nil || table.Type() == lua.LTNil {
		return nil, ErrNoResultProvide
	}

	var hookResult []*AvailableHookResultItem
	err = codec.Unmarshal(table, &hookResult)
	if err != nil {
		return nil, fmt.Errorf("failed to unmarshal the return value: %w", err)
	}

	return hookResult, nil
}

// AvailableEnv returns the environment variables the last Available hook read.
// The cache key includes their values so one environment cannot reuse a result
// produced under another. Names read while the plugin loads are included in
// every result, and so are reads through a local kept from os.getenv. The
// slice is a copy.
func (l *LuaPlugin) AvailableEnv() []string {
	return append([]string(nil), l.availableEnv...)
}

// installGetenvTrace replaces os.getenv before the plugin chunk runs and
// leaves that function in place for the life of the VM. Rebinding it per
// call misses a load-time read, a reference captured at load, and a module
// that captures the function the first time it is required.
func (l *LuaPlugin) installGetenvTrace(L *lua.LState) {
	osTable, ok := L.GetGlobal("os").(*lua.LTable)
	if !ok {
		return
	}
	original := osTable.RawGetString("getenv")
	if original.Type() != lua.LTFunction {
		return
	}
	l.loadEnv = map[string]struct{}{}
	l.recordLoad = true
	osTable.RawSetString("getenv", L.NewFunction(func(state *lua.LState) int {
		key := state.CheckString(1)
		l.recordEnv(key)
		state.Push(original)
		state.Push(lua.LString(key))
		state.Call(1, 1)
		return 1
	}))
}

func (l *LuaPlugin) recordEnv(name string) {
	if l.callEnv != nil {
		l.callEnv[name] = struct{}{}
		return
	}
	if l.recordLoad && l.loadEnv != nil {
		l.loadEnv[name] = struct{}{}
	}
}

func (l *LuaPlugin) finishLoadTrace() {
	// Reads after the chunk has loaded belong to a call recorder or to nobody.
	l.recordLoad = false
}

func (l *LuaPlugin) beginCallTrace() {
	l.callEnv = map[string]struct{}{}
}

func (l *LuaPlugin) endCallTrace() {
	merged := make(map[string]struct{}, len(l.loadEnv)+len(l.callEnv))
	for name := range l.loadEnv {
		merged[name] = struct{}{}
	}
	for name := range l.callEnv {
		merged[name] = struct{}{}
	}
	names := make([]string, 0, len(merged))
	for name := range merged {
		names = append(names, name)
	}
	sort.Strings(names)
	l.availableEnv = names
	l.callEnv = nil
}

func (l *LuaPlugin) PreInstall(ctx *PreInstallHookCtx) (*PreInstallHookResult, error) {
	L := l.vm.Instance
	installed, err := codec.Marshal(L, ctx.InstalledSdks)
	if err != nil {
		return nil, err
	}
	options, err := codec.Marshal(L, ctx.Options)
	if err != nil {
		return nil, err
	}
	ctxTable := L.NewTable()
	ctxTable.RawSetString("version", lua.LString(ctx.Version))
	ctxTable.RawSetString("installedSdks", installed)
	ctxTable.RawSetString("options", options)
	if pathFor := ctx.InstallPathFor; pathFor != nil {
		ctxTable.RawSetString("installPathFor", L.NewFunction(func(L *lua.LState) int {
			path, err := pathFor(L.CheckString(1))
			if err != nil {
				L.Push(lua.LNil)
				L.Push(lua.LString(err.Error()))
				return 2
			}
			L.Push(lua.LString(path))
			return 1
		}))
	}
	table, err := l.CallFunction("PreInstall", ctxTable)
	if err != nil {
		return nil, err
	}
	if table == nil || table.Type() == lua.LTNil {
		return nil, ErrNoResultProvide
	}
	hookResult := PreInstallHookResult{}
	err = codec.Unmarshal(table, &hookResult)
	if err != nil {
		return nil, fmt.Errorf("failed to unmarshal the return value: %w", err)
	}
	return &hookResult, nil
}

func (l *LuaPlugin) EnvKeys(ctx *EnvKeysHookCtx) ([]*EnvKeysHookResultItem, error) {
	L := l.vm.Instance
	ctxTable, err := codec.Marshal(L, ctx)
	if err != nil {
		return nil, err
	}
	table, err := l.CallFunction("EnvKeys", ctxTable)
	if err != nil {
		return nil, err
	}
	if table == nil || table.Type() == lua.LTNil {
		return nil, ErrNoResultProvide
	}

	var hookResult []*EnvKeysHookResultItem
	err = codec.Unmarshal(table, &hookResult)
	if err != nil {
		return nil, fmt.Errorf("failed to unmarshal the return value: %w", err)
	}
	if len(hookResult) == 0 {
		return nil, ErrNoResultProvide
	}
	return hookResult, nil
}

func (l *LuaPlugin) PreUse(ctx *PreUseHookCtx) (*PreUseHookResult, error) {
	L := l.vm.Instance
	ctxTable, err := codec.Marshal(L, ctx)
	if err != nil {
		return nil, err
	}
	table, err := l.CallFunction("PreUse", ctxTable)
	if err != nil {
		return nil, err
	}
	if table == nil || table.Type() == lua.LTNil {
		return nil, ErrNoResultProvide
	}
	hookResult := PreUseHookResult{}
	err = codec.Unmarshal(table, &hookResult)
	if err != nil {
		return nil, fmt.Errorf("failed to unmarshal the return value: %w", err)
	}
	return &hookResult, nil
}

func (l *LuaPlugin) PreUninstall(ctx *PreUninstallHookCtx) error {
	L := l.vm.Instance
	ctxTable, err := codec.Marshal(L, ctx)
	if err != nil {
		return err
	}
	_, err = l.CallFunction("PreUninstall", ctxTable)
	return err
}

func (l *LuaPlugin) PostInstall(ctx *PostInstallHookCtx) error {
	L := l.vm.Instance
	ctxTable, err := codec.Marshal(L, ctx)
	if err != nil {
		return err
	}
	_, err = l.CallFunction("PostInstall", ctxTable)
	return err
}

func (l *LuaPlugin) RollbackInstall(ctx *RollbackInstallHookCtx) error {
	L := l.vm.Instance
	ctxTable, err := codec.Marshal(L, ctx)
	if err != nil {
		return err
	}
	_, err = l.CallFunction("RollbackInstall", ctxTable)
	return err
}

func (l *LuaPlugin) PostMigrate(ctx *PostMigrateHookCtx) error {
	L := l.vm.Instance
	ctxTable, err := codec.Marshal(L, ctx)
	if err != nil {
		return err
	}
	_, err = l.CallFunction("PostMigrate", ctxTable)
	return err
}

func (l *LuaPlugin) ParseLegacyFile(ctx *ParseLegacyFileHookCtx) (*ParseLegacyFileResult, error) {
	L := l.vm.Instance
	ctxTable, err := codec.Marshal(L, ctx)
	if err != nil {
		return nil, err
	}
	table, err := l.CallFunction("ParseLegacyFile", ctxTable)
	if err != nil {
		return nil, err
	}
	if table == nil || table.Type() == lua.LTNil {
		return nil, ErrNoResultProvide
	}
	hookResult := ParseLegacyFileResult{}
	err = codec.Unmarshal(table, &hookResult)
	if err != nil {
		return nil, fmt.Errorf("failed to unmarshal the return value: %w", err)
	}
	return &hookResult, nil
}

func (l *LuaPlugin) Fingerprint(ctx *FingerprintHookCtx) (*FingerprintHookResult, error) {
	L := l.vm.Instance
	ctxTable, err := codec.Marshal(L, ctx)
	if err != nil {
		return nil, err
	}
	table, err := l.CallFunction("Fingerprint", ctxTable)
	if err != nil {
		return nil, err
	}
	if table == nil || table.Type() == lua.LTNil {
		return nil, ErrNoResultProvide
	}
	hookResult := FingerprintHookResult{}
	err = codec.Unmarshal(table, &hookResult)
	if err != nil {
		return nil, fmt.Errorf("failed to unmarshal the return value: %w", err)
	}
	if len(hookResult.Facts) == 0 {
		return nil, ErrNoResultProvide
	}
	return &hookResult, nil
}

func (l *LuaPlugin) Detect(ctx *DetectHookCtx) ([]*DetectHookResultItem, error) {
	L := l.vm.Instance
	ctxTable, err := codec.Marshal(L, ctx)
	if err != nil {
		return nil, err
	}
	table, err := l.CallFunction("Detect", ctxTable)
	if err != nil {
		return nil, err
	}
	if table == nil || table.Type() == lua.LTNil {
		return nil, ErrNoResultProvide
	}
	var hookResult []*DetectHookResultItem
	err = codec.Unmarshal(table, &hookResult)
	if err != nil {
		return nil, fmt.Errorf("failed to unmarshal the return value: %w", err)
	}
	return hookResult, nil
}

func (l *LuaPlugin) Paths(ctx *PathsHookCtx) (*PathsHookResult, error) {
	l.runDeferredHook("Paths")
	if err := l.broken["Paths"]; err != nil {
		return nil, err
	}
	L := l.vm.Instance
	ctxTable, err := codec.Marshal(L, ctx)
	if err != nil {
		return nil, err
	}
	table, err := l.CallFunction("Paths", ctxTable)
	if err != nil {
		return nil, err
	}
	if table == nil || table.Type() == lua.LTNil {
		return nil, ErrNoResultProvide
	}
	hookResult := PathsHookResult{}
	err = codec.Unmarshal(table, &hookResult)
	if err != nil {
		return nil, fmt.Errorf("failed to unmarshal the return value: %w", err)
	}
	if len(hookResult.Paths) == 0 {
		return nil, ErrNoResultProvide
	}
	return &hookResult, nil
}

func (l *LuaPlugin) CallFunction(funcName string, args ...lua.LValue) (lua.LValue, error) {
	if !l.development {
		logger.Debugf("CallFunction: %s\n", funcName)
	}

	table, err := l.vm.CallFunction(l.pluginObj, funcName, args...)

	var refusal *RefusalError
	if errors.As(err, &refusal) {
		logger.Debugf("%s hook refused: %s\n%s\n", funcName, refusal.Message, refusal.Traceback)
	}

	return table, err
}

func CreateLuaPlugin(pluginDirPath string, envCtx *env.RuntimeEnvContext) (*LuaPlugin, *Metadata, error) {
	vm := luai.NewLuaVM()
	if err := vm.Prepare(&module.PreloadOptions{
		Config: envCtx.UserConfig,
	}); err != nil {
		vm.Close()
		return nil, nil, err
	}
	if writer := currentExecStdioWriter(); writer != nil {
		redirectLuaIO(vm.Instance, writer, false)
	}
	var github *config.GitHub
	if envCtx.UserConfig != nil {
		github = envCtx.UserConfig.GitHub
	}
	p, metadata, err := loadLuaPlugin(vm, pluginDirPath, newRuntimeInfo(
		string(util.GetOSType()), string(util.GetArchType()), envCtx.RuntimeVersion, pluginDirPath, github), hostEnvType)
	if err != nil {
		vm.Close()
	}
	return p, metadata, err
}

// loadLuaPlugin loads into a prepared VM. Its caller owns the VM on failure.
func loadLuaPlugin(vm *luai.LuaVM, pluginDirPath string, runtime RuntimeInfo, envType func() string) (*LuaPlugin, *Metadata, error) {
	source := &LuaPlugin{vm: vm, deferred: map[string]string{}, broken: map[string]error{}}
	// The wrapper has to be in place before the chunk runs, or a local copy
	// of os.getenv and a read at file scope never reach the cache key.
	source.installGetenvTrace(vm.Instance)
	defer source.finishLoadTrace()

	mainPath := filepath.Join(pluginDirPath, "main.lua")
	// main.lua first
	if util.FileExists(mainPath) {
		vm.LimitPackagePath(pluginDirPath)
		if err := vm.Instance.DoFile(mainPath); err != nil {
			return nil, nil, err
		}
	} else {
		// Limit package search scope, hooks directory search priority is higher than lib directory
		vm.LimitPackagePath(filepath.Join(pluginDirPath, "hooks"), filepath.Join(pluginDirPath, "lib"))

		// load metadata file
		metadataPath := filepath.Join(pluginDirPath, "metadata.lua")
		if !util.FileExists(metadataPath) {
			return nil, nil, fmt.Errorf("plugin invalid, metadata file not found")
		}

		if err := vm.Instance.DoFile(metadataPath); err != nil {
			return nil, nil, fmt.Errorf("failed to load metadata file, %w", err)
		}

		// load hook func files
		for _, hf := range HookFuncMap {
			hp := filepath.Join(pluginDirPath, "hooks", hf.Filename+".lua")

			if !hf.Required && !util.FileExists(hp) {
				continue
			}
			if hf.MayBeField {
				source.deferred[hf.Name] = hp
				continue
			}
			if err := vm.Instance.DoFile(hp); err != nil {
				return nil, nil, fmt.Errorf("failed to load [%s] hook function: %w", hf.Name, err)
			}
		}
	}

	// !!!! Must be set after loading the script to prevent overwriting!
	// set OS_TYPE and ARCH_TYPE
	vm.Instance.SetGlobal(luai.OsType, lua.LString(runtime.OsType))
	vm.Instance.SetGlobal(luai.ArchType, lua.LString(runtime.ArchType))

	r, err := codec.Marshal(vm.Instance, runtime)
	if err != nil {
		return nil, nil, err
	}

	if runtime.OsType == "linux" && envType != nil {
		installEnvType(vm.Instance, r.(*lua.LTable), envType)
	}
	vm.Instance.SetGlobal(luai.Runtime, r)
	pluginObj := vm.Instance.GetGlobal(luai.PluginObjKey)
	if pluginObj.Type() == lua.LTNil {
		return nil, nil, fmt.Errorf("plugin object not found")
	}
	PLUGIN, ok := pluginObj.(*lua.LTable)
	if !ok {
		return nil, nil, fmt.Errorf("PLUGIN must be a table, got %s", pluginObj.Type())
	}
	for _, hook := range HookFuncMap {
		value := PLUGIN.RawGetString(hook.Name)
		if value != lua.LNil && value.Type() != lua.LTFunction && !hook.MayBeField {
			return nil, nil, fmt.Errorf("[%s] must be a function, got %s", hook.Name, value.Type())
		}
	}
	pluginInfo := &Metadata{}
	if err = codec.Unmarshal(PLUGIN, pluginInfo); err != nil {
		return nil, nil, err
	}
	pluginInfo.Depends = dependsOf(PLUGIN, pluginInfo.Name)
	pluginInfo.CanSkipInstallerCleanup = PLUGIN.RawGetString("canSkipInstallerCleanup") == lua.LTrue

	navigator, err := codec.Marshal(vm.Instance, codec.Navigator{
		UserAgent: luai.ComputeUserAgent(runtime.Version, pluginInfo.Name, pluginInfo.Version),
	})
	if err != nil {
		return nil, nil, err
	}
	vm.Instance.SetGlobal(codec.NavigatorObjKey, navigator)

	source.pluginObj = PLUGIN

	return source, pluginInfo, nil
}

// dependsOf returns the plugin names in PLUGIN.depends of the plugin called name,
// in lower case. Whatever is not the name of another plugin is left out.
func dependsOf(pluginObj *lua.LTable, name string) []string {
	list, ok := pluginObj.RawGetString("depends").(*lua.LTable)
	if !ok {
		return nil
	}
	var depends []string
	for i := 1; i <= list.Len(); i++ {
		entry, ok := list.RawGetInt(i).(lua.LString)
		if !ok || !IsValidName(string(entry)) || strings.EqualFold(string(entry), name) {
			continue
		}
		if dependency := strings.ToLower(string(entry)); !slices.Contains(depends, dependency) {
			depends = append(depends, dependency)
		}
	}
	return depends
}
