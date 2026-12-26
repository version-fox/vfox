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
	"fmt"
	"time"
)

// Plugin contains settings for Lua plugins.
type Plugin struct {
	HTTP *HTTP `yaml:"http"`
}

// HTTP configures the Lua HTTP module. Retries and RetryWait also apply to the
// archives vfox downloads for a plugin. Zero inherits the shared setting, or uses
// the built-in default when no shared setting is provided.
type HTTP struct {
	Timeout         time.Duration `yaml:"timeout"`
	DownloadTimeout time.Duration `yaml:"downloadTimeout"`
	Retries         int           `yaml:"retries"`
	RetryWait       time.Duration `yaml:"retryWait"`
}

func (h *HTTP) Validate() error {
	if h == nil {
		return nil
	}
	if h.Timeout < 0 {
		return fmt.Errorf("plugin.http.timeout must not be negative")
	}
	if h.DownloadTimeout < 0 {
		return fmt.Errorf("plugin.http.downloadTimeout must not be negative")
	}
	if h.Retries < 0 {
		return fmt.Errorf("plugin.http.retries must not be negative")
	}
	if h.RetryWait < 0 {
		return fmt.Errorf("plugin.http.retryWait must not be negative")
	}
	return nil
}

// Timeouts resolves defaults without changing the stored configuration, so
// omitted user fields can still inherit values from the shared configuration.
func (h *HTTP) Timeouts() (request, download time.Duration) {
	request, download = 30*time.Second, 30*time.Minute
	if h != nil {
		if h.Timeout > 0 {
			request = h.Timeout
		}
		if h.DownloadTimeout > 0 {
			download = h.DownloadTimeout
		}
	}
	return
}

// Retry resolves defaults as Timeouts does. retries applies to the archives
// vfox downloads; a call in a plugin is only repeated if it asks for it.
func (h *HTTP) Retry() (retries int, wait time.Duration) {
	wait = time.Second
	if h != nil {
		retries = h.Retries
		if h.RetryWait > 0 {
			wait = h.RetryWait
		}
	}
	return
}

func mergeHTTP(shared, user *HTTP) *HTTP {
	result := &HTTP{}
	if shared != nil {
		*result = *shared
	}
	if user != nil {
		if user.Timeout != 0 {
			result.Timeout = user.Timeout
		}
		if user.DownloadTimeout != 0 {
			result.DownloadTimeout = user.DownloadTimeout
		}
		if user.Retries != 0 {
			result.Retries = user.Retries
		}
		if user.RetryWait != 0 {
			result.RetryWait = user.RetryWait
		}
	}
	return result
}
