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
 *
 */

package plugin

import (
	"strings"
	"testing"

	"github.com/version-fox/vfox/internal/config"
	"github.com/version-fox/vfox/internal/env"
)

// hookCalls calls each hook with an empty context.
var hookCalls = map[string]func(*Wrapper) error{
	"Available":       func(p *Wrapper) error { _, err := p.Available(&AvailableHookCtx{}); return err },
	"PreInstall":      func(p *Wrapper) error { _, err := p.PreInstall(&PreInstallHookCtx{}); return err },
	"EnvKeys":         func(p *Wrapper) error { _, err := p.EnvKeys(&EnvKeysHookCtx{}); return err },
	"PostInstall":     func(p *Wrapper) error { return p.PostInstall(&PostInstallHookCtx{}) },
	"RollbackInstall": func(p *Wrapper) error { return p.RollbackInstall(&RollbackInstallHookCtx{}) },
	"PostMigrate":     func(p *Wrapper) error { return p.PostMigrate(&PostMigrateHookCtx{}) },
	"PreUse":          func(p *Wrapper) error { _, err := p.PreUse(&PreUseHookCtx{}); return err },
	"ParseLegacyFile": func(p *Wrapper) error { _, err := p.ParseLegacyFile(&ParseLegacyFileHookCtx{}); return err },
	"PreUninstall":    func(p *Wrapper) error { return p.PreUninstall(&PreUninstallHookCtx{}) },
	"Fingerprint":     func(p *Wrapper) error { _, err := p.Fingerprint(&FingerprintHookCtx{}); return err },
	"Detect":          func(p *Wrapper) error { _, err := p.Detect(&DetectHookCtx{}); return err },
	"Paths":           func(p *Wrapper) error { _, err := p.Paths(&PathsHookCtx{}); return err },
}

// os.exit in an installed plugin used to end the whole vfox process (#1097).
func TestOsExitInAHookIsAnError(t *testing.T) {
	for name := range HookFuncMap {
		t.Run(name, func(t *testing.T) {
			call, ok := hookCalls[name]
			if !ok {
				t.Fatalf("no call for the hook %s", name)
			}
			p := newTestPlugin(t, "function PLUGIN:"+name+"(ctx) os.exit(3) end")
			if err := call(p); err == nil || !strings.Contains(err.Error(), "os.exit(3) called") {
				t.Errorf("error = %v, want os.exit(3) called", err)
			}
		})
	}
}

func TestOsExitWhileAPluginLoadsIsAnError(t *testing.T) {
	dir := t.TempDir()
	writePluginFile(t, dir, "main.lua", minimalPlugin+"os.exit()")
	p, err := CreatePlugin(dir, &env.RuntimeEnvContext{UserConfig: config.DefaultConfig})
	if p != nil {
		defer p.Close()
	}
	if err == nil || !strings.Contains(err.Error(), "os.exit(0) called") {
		t.Errorf("error = %v, want os.exit(0) called", err)
	}
}
