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

package cache

import (
	"encoding/gob"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"gopkg.in/yaml.v3"
)

const (
	NeverExpired ExpireTime = -1
)

// Duration is a duration that represents the cache duration and some special values
// -1: never expire
// 0: never cache
type Duration time.Duration

func (d Duration) MarshalYAML() (interface{}, error) {
	switch d {
	case -1:
		return -1, nil
	case 0:
		return 0, nil
	default:
		return d.String(), nil
	}
}

func (d *Duration) UnmarshalYAML(node *yaml.Node) error {
	var data any
	err := node.Decode(&data)
	if err != nil {
		return err
	}
	switch va := data.(type) {
	case int:
		// The numbers MarshalYAML writes. Any other has no unit: 3600 would be
		// read as nanoseconds, which turns the cache off.
		if va != 0 && va != -1 {
			return notADuration(node)
		}
		*d = Duration(va)
	case string:
		// Read what "vfox config" accepts: a quoted -1, and units in any case.
		if va == "-1" {
			*d = -1
			return nil
		}
		pd, err := time.ParseDuration(strings.ToLower(va))
		if err != nil {
			return err
		}
		if pd < 0 {
			return fmt.Errorf("invalid cache duration %q: must be -1 (never expires), 0 (does not cache) or a duration", va)
		}
		if pd > 0 && pd < time.Second {
			return fmt.Errorf("invalid cache duration %q: must be at least 1s", va)
		}
		*d = Duration(pd)
	default:
		return notADuration(node)
	}
	return nil
}

func notADuration(node *yaml.Node) error {
	value := strconv.Quote(node.Value)
	switch node.Kind { // these have no value of their own
	case yaml.SequenceNode:
		value = "(a list)"
	case yaml.MappingNode:
		value = "(a mapping)"
	}
	return fmt.Errorf("line %d: invalid cache duration %s: must be -1 (never expires), 0 (does not cache) or a duration such as 12h", node.Line, value)
}

func (d Duration) String() string {
	switch d {
	case -1:
		return "-1"
	case 0:
		return "0"
	}

	duration := time.Duration(d)
	if duration >= time.Second && duration%time.Second != 0 {
		return duration.String()
	}

	var str string
	if h := int(duration.Hours()); h > 0 {
		str = fmt.Sprintf("%dh", h)
	}
	if m := int(duration.Minutes()) % 60; m > 0 {
		str = fmt.Sprintf("%s%dm", str, m)
	}
	if s := int(duration.Seconds()) % 60; s > 0 {
		str = fmt.Sprintf("%s%ds", str, s)
	}

	return str
}

// ExpireTime in UnixNano
type ExpireTime int64

// Value CacheValue is a byte slice that can be unmarshaled into any type
type Value []byte

// Unmarshal the CacheValue into the given value
func (c Value) Unmarshal(v any) error {
	return json.Unmarshal(c, v)
}

// NewValue marshals the given value into a CacheValue
func NewValue(v any) (Value, error) {
	return json.Marshal(v)
}

// Item is a cache item
type Item struct {
	Val    []byte
	Expire int64 // Expire time in UnixNano, -1 means never expire
	Touch  int64 // UnixNano when the item was stored; older files decode as 0
}

// FileCache is a cache that saves to a file
type FileCache struct {
	mu    sync.RWMutex
	items map[string]Item
	path  string
}

// NewFileCache creates a new FileCache
func NewFileCache(path string) (*FileCache, error) {
	fc := EmptyFileCache(path)
	if err := fc.loadFromFile(path); err != nil {
		return nil, err
	}
	return fc, nil
}

// EmptyFileCache is a cache that does not read path. The next Close replaces
// whatever is there, which is how a truncated file is recovered.
func EmptyFileCache(path string) *FileCache {
	return &FileCache{
		items: make(map[string]Item),
		path:  path,
	}
}

// Set a key value pair with a duration
func (c *FileCache) Set(key string, value Value, expireTime ExpireTime) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now()
	c.dropExpiredLocked(now.UnixNano())
	item := Item{Val: value, Touch: now.UnixNano()}
	if expireTime == NeverExpired {
		item.Expire = int64(NeverExpired)
	} else {
		item.Expire = now.Add(time.Duration(expireTime)).UnixNano()
	}
	c.items[key] = item
}

// Get a value by key
func (c *FileCache) Get(key string) (Value, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	item, exists := c.items[key]
	if !exists {
		return nil, false
	}
	if item.Expire != int64(NeverExpired) && time.Now().UnixNano() > item.Expire {
		delete(c.items, key)
		return nil, false
	}
	return item.Val, true
}

// Len reports how many items are stored, including ones already expired that
// have not been read or written since.
func (c *FileCache) Len() int {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return len(c.items)
}

// Keys returns the stored keys.
func (c *FileCache) Keys() []string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	keys := make([]string, 0, len(c.items))
	for key := range c.items {
		keys = append(keys, key)
	}
	return keys
}

// DeleteWhere removes every key for which drop returns true.
func (c *FileCache) DeleteWhere(drop func(key string) bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for key := range c.items {
		if drop(key) {
			delete(c.items, key)
		}
	}
}

// KeepNewest leaves at most n keys for which match returns true, preferring
// the ones stored most recently. Keys that do not match are left alone.
func (c *FileCache) KeepNewest(n int, match func(key string) bool) {
	if n < 1 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	type pair struct {
		key   string
		touch int64
	}
	matched := make([]pair, 0)
	for key, item := range c.items {
		if match(key) {
			matched = append(matched, pair{key, item.Touch})
		}
	}
	if len(matched) <= n {
		return
	}
	sort.Slice(matched, func(i, j int) bool {
		if matched[i].touch == matched[j].touch {
			return matched[i].key < matched[j].key
		}
		return matched[i].touch < matched[j].touch
	})
	for i := 0; i < len(matched)-n; i++ {
		delete(c.items, matched[i].key)
	}
}

func (c *FileCache) dropExpiredLocked(now int64) {
	for key, item := range c.items {
		if item.Expire != int64(NeverExpired) && now > item.Expire {
			delete(c.items, key)
		}
	}
}

// Remove a key from the cache
func (c *FileCache) Remove(key string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.items, key)
}

// Close drops expired items and saves to path by writing a temporary file
// in the same directory and renaming it over path. A crash while writing
// leaves the previous file intact. The temporary file is created by
// os.CreateTemp with mode 0600, and that mode is kept: the mode is not raised
// afterwards, so a restrictive umask is never loosened.
func (c *FileCache) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.dropExpiredLocked(time.Now().UnixNano())

	dir := filepath.Dir(c.path)
	tmp, err := os.CreateTemp(dir, filepath.Base(c.path)+".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	success := false
	defer func() {
		if !success {
			_ = os.Remove(tmpName)
		}
	}()
	if err := gob.NewEncoder(tmp).Encode(c.items); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, c.path); err != nil {
		return err
	}
	success = true
	return nil
}

// loadFromFile loads the cache from a file
func (c *FileCache) loadFromFile(filename string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	file, err := os.Open(filename)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	defer func() { _ = file.Close() }()
	decoder := gob.NewDecoder(file)
	return decoder.Decode(&c.items)
}
