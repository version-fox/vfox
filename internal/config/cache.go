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

package config

import (
	"time"

	"github.com/version-fox/vfox/internal/shared/cache"
	"gopkg.in/yaml.v3"
)

var (
	EmptyCache = &Cache{
		AvailableHookDuration: cache.Duration(12 * time.Hour),
	}
)

// Cache is the cache configuration
type Cache struct {
	AvailableHookDuration cache.Duration `yaml:"availableHookDuration"` // Available hook result cache time
}

// UnmarshalYAML keeps the default duration when the file declares the section
// without it. Otherwise "cache: {}" would switch the cache off.
func (c *Cache) UnmarshalYAML(value *yaml.Node) error {
	type plain Cache
	decoded := plain(*EmptyCache)
	if err := value.Decode(&decoded); err != nil {
		return err
	}
	*c = Cache(decoded)
	return nil
}
