/*
 *    Copyright 2027 Han Li and contributors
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

package internal

import (
	"github.com/version-fox/vfox/internal/plugin"
)

// AddedPlugin is an added plugin as `vfox doctor --report` lists it.
type AddedPlugin struct {
	Name    string
	Version string // empty if the plugin does not load
	Loads   bool
}

// AddedPlugins lists the added plugins by name. One that does not load is in the
// list too. It runs no hook.
func (m *Manager) AddedPlugins() []AddedPlugin {
	var added []AddedPlugin
	for _, name := range m.PluginNames() {
		s, err := m.LookupSdk(name)
		if err == nil {
			added = append(added, AddedPlugin{Name: name, Version: s.Metadata().PluginMetadata.Version, Loads: true})
			continue
		}
		if m.isAddedPlugin(name, plugin.DirPath(m.RuntimeEnvContext.PathMeta.Shared.Plugins, name)) {
			added = append(added, AddedPlugin{Name: name})
		}
	}
	return added
}

// HostLibc is the C library plugins see in RUNTIME.envType, "gnu" or "musl". It
// is "" on a system other than Linux and when it cannot be told.
func HostLibc() string {
	return plugin.HostEnvType()
}
