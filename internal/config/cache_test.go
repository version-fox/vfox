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
	"strings"
	"testing"
	"time"

	"github.com/version-fox/vfox/internal/shared/cache"
	"gopkg.in/yaml.v3"
)

func TestCacheDuration_MarshalYAML(t *testing.T) {
	tests := []struct {
		name    string
		cd      cache.Duration
		want    interface{}
		wantErr bool
	}{
		{"Negative", cache.Duration(-1), -1, false},
		{"Zero", cache.Duration(0), 0, false},
		{"Positive", cache.Duration(time.Hour), "1h", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := tt.cd.MarshalYAML()
			if (err != nil) != tt.wantErr {
				t.Errorf("MarshalYAML() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
			if got != tt.want {
				t.Errorf("MarshalYAML() got = %v, want %v", got, tt.want)
			}
		})
	}
}

// A section without the duration, or with an empty one, keeps the default. It
// does not switch the cache off.
func TestCacheKeepsTheDefaultDuration(t *testing.T) {
	for content, want := range map[string]cache.Duration{
		"cache:\n":                              EmptyCache.AvailableHookDuration,
		"cache: {}\n":                           EmptyCache.AvailableHookDuration,
		"cache:\n  availableHookDuration:\n":    EmptyCache.AvailableHookDuration,
		"cache:\n  availableHookDuration: ~\n":  EmptyCache.AvailableHookDuration,
		"cache:\n  availableHookDuration: 0\n":  0,
		"cache:\n  availableHookDuration: -1\n": -1,
	} {
		loaded, err := NewConfigWithPath(writeConfigFile(t, content))
		if err != nil {
			t.Errorf("%q: %v", content, err)
		} else if got := loaded.Cache.AvailableHookDuration; got != want {
			t.Errorf("%q = %v, want %v", content, got, want)
		}
	}
	if EmptyCache.AvailableHookDuration != cache.Duration(12*time.Hour) {
		t.Errorf("reading a file changed the default to %v", EmptyCache.AvailableHookDuration)
	}
}

// The error says where the value is and what it is.
func TestCacheDurationErrorNamesTheValue(t *testing.T) {
	for value, want := range map[string]string{
		"3600":        `line 2: invalid cache duration "3600": must be -1`,
		"true":        `line 2: invalid cache duration "true": must be -1`,
		"[12h]":       `line 2: invalid cache duration (a list): must be -1`,
		"{hours: 12}": `line 2: invalid cache duration (a mapping): must be -1`,
	} {
		_, err := NewConfigWithPath(writeConfigFile(t, "cache:\n  availableHookDuration: "+value+"\n"))
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("availableHookDuration: %s gives the error %v, want %q in it", value, err, want)
		}
	}
}

func TestCacheDuration_UnmarshalYAML(t *testing.T) {
	tests := []struct {
		name    string
		node    *yaml.Node
		want    cache.Duration
		wantErr bool
	}{
		{"Negative", &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!int", Value: "-1"}, cache.Duration(-1), false},
		{"Zero", &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!int", Value: "0"}, cache.Duration(0), false},
		{"Positive", &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "1h"}, cache.Duration(time.Hour), false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cd := cache.Duration(0)
			if err := cd.UnmarshalYAML(tt.node); (err != nil) != tt.wantErr {
				t.Errorf("UnmarshalYAML() error = %v, wantErr %v", err, tt.wantErr)
			}
			if cd != tt.want {
				t.Errorf("UnmarshalYAML() got = %v, want %v", cd, tt.want)
			}
		})
	}
}
