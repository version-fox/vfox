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

package cache

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"gopkg.in/yaml.v3"
)

type kv struct {
	key   string
	value Value
}

type test1 struct {
	V1 string
	V2 int
	V3 bool
}

func newKv(t *testing.T, v any) Value {
	value, err := NewValue(v)
	if err != nil {
		t.Fatalf("Failed to create value: %v", err)
	}
	return value
}

func TestDurationString(t *testing.T) {
	for d, want := range map[time.Duration]string{
		time.Minute + 2500*time.Millisecond: "1m2.5s",
		90 * time.Minute:                    "1h30m",
		500 * time.Millisecond:              "500ms",
		-5 * time.Second:                    "-5s",
	} {
		if got := Duration(d).String(); got != want {
			t.Errorf("Duration(%v).String() = %q, want %q", d, got, want)
		}
	}
}

func TestDurationUnmarshalYAML(t *testing.T) {
	for text, want := range map[string]Duration{
		"24H":   Duration(24 * time.Hour),
		"1h30M": Duration(90 * time.Minute),
		"'-1'":  -1,
		"-1":    -1,
		"0":     0,
	} {
		var d Duration
		if err := yaml.Unmarshal([]byte(text), &d); err != nil {
			t.Errorf("yaml.Unmarshal(%s) error: %v", text, err)
		} else if d != want {
			t.Errorf("yaml.Unmarshal(%s) = %v, want %v", text, time.Duration(d), time.Duration(want))
		}
	}
	// "vfox config" refuses these, so the file does too.
	for _, text := range []string{
		"-5m", "-1s", "500ms",
		"3600", "24", "-5", "99999999999999999999", "1.5", "0.0", "true", "2026-12-22", "[12h]", "{hours: 12}",
	} {
		var d Duration
		if err := yaml.Unmarshal([]byte(text), &d); err == nil {
			t.Errorf("yaml.Unmarshal(%s) = %v, want an error", text, time.Duration(d))
		}
	}
}

func TestFileCache(t *testing.T) {
	cache, err := NewFileCache("testfile.cache")
	if err != nil {
		t.Errorf("Failed to create cache: %v", err)
	}
	testdata := []kv{
		{"test1", Value("test1")},
		{"test2", newKv(t, true)},
		{"test3", newKv(t, 123)},
		{"test4", newKv(t, 'c')},
		{"test5", nil},
	}
	t.Run("TestSimpleType", func(t *testing.T) {

		for _, d := range testdata {
			cache.Set(d.key, d.value, NeverExpired)
		}

		for _, d := range testdata {
			v, ok := cache.Get(d.key)
			if !ok {
				t.Errorf("Failed to get key %s", d.key)
			}
			if string(v) != string(d.value) {
				t.Errorf("Expected %s, got %s", string(d.value), string(v))
			}
		}
	})

	t.Run("TestStructType", func(t *testing.T) {
		td1 := test1{
			V1: "test",
			V2: 123,
			V3: true,
		}
		cache.Set("test5", newKv(t, td1), NeverExpired)

		v, ok := cache.Get("test5")
		if !ok {
			t.Errorf("Failed to get key test5")
		}
		result := test1{}
		if err = v.Unmarshal(&result); err != nil {
			t.Errorf("Failed to unmarshal: %v", err)
		}
		if result.V1 != td1.V1 || result.V2 != td1.V2 || result.V3 != td1.V3 {
			t.Errorf("Expected %v, got %v", td1, result)
		}
	})

	t.Run("TestExpire", func(t *testing.T) {
		el := len(cache.items)
		cache.Set("test6", newKv(t, "123"), ExpireTime(time.Second))
		time.Sleep(time.Second * 2)

		_, ok := cache.Get("test6")
		if ok {
			t.Errorf("Expected key test6 to be expired")
		}
		if len(cache.items) != el {
			t.Errorf("Expected %d items, got %d", el, len(cache.items))
		}
	})

	t.Run("TestRemove", func(t *testing.T) {
		cache.Set("test7", newKv(t, "123"), NeverExpired)
		cache.Remove("test7")
		_, ok := cache.Get("test7")
		if ok {
			t.Errorf("Expected key test7 to be removed")
		}
	})

	t.Run("TestToFile", func(t *testing.T) {
		for _, d := range testdata {
			cache.Set(d.key, d.value, NeverExpired)
		}

		if err := cache.Close(); err != nil {
			t.Errorf("Failed to close cache: %v", err)
		}

		newCache, err := NewFileCache("testfile.cache")
		if err != nil {
			t.Errorf("Failed to create cache: %v", err)
		}
		for _, d := range testdata {
			v, ok := newCache.Get(d.key)
			if !ok {
				t.Errorf("Failed to get key %s", d.key)
			}
			if string(v) != string(d.value) {
				t.Errorf("Expected %s, got %s", string(d.value), string(v))
			}
		}
	})

	defer os.Remove("testfile.cache")
}

func TestCloseDropsExpiredItemsThatWereNotRead(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cache")
	fc, err := NewFileCache(path)
	if err != nil {
		t.Fatal(err)
	}
	fc.Set("keep", newKv(t, "a"), NeverExpired)
	fc.Set("old", newKv(t, "b"), ExpireTime(time.Millisecond))
	time.Sleep(5 * time.Millisecond)
	if err := fc.Close(); err != nil {
		t.Fatal(err)
	}
	loaded, err := NewFileCache(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := loaded.Get("old"); ok {
		t.Fatal("expired item was written")
	}
	if _, ok := loaded.Get("keep"); !ok {
		t.Fatal("live item missing")
	}
}

func TestNewFileCacheRejectsEmptyFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cache")
	if err := os.WriteFile(path, nil, 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := NewFileCache(path); err == nil {
		t.Fatal("empty file decoded")
	}
	fresh := EmptyFileCache(path)
	fresh.Set("k", newKv(t, "v"), NeverExpired)
	if err := fresh.Close(); err != nil {
		t.Fatal(err)
	}
	loaded, err := NewFileCache(path)
	if err != nil {
		t.Fatal(err)
	}
	got, ok := loaded.Get("k")
	if !ok || string(got) != string(newKv(t, "v")) {
		t.Fatalf("replaced file = %q, ok %v", got, ok)
	}
}

func TestCloseCreatesPrivateFile(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX file modes")
	}
	path := filepath.Join(t.TempDir(), "cache")
	fc := EmptyFileCache(path)
	fc.Set("k", newKv(t, "v"), NeverExpired)
	if err := fc.Close(); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm()&0o077 != 0 {
		t.Fatalf("mode = %v, want no access for group or others", info.Mode().Perm())
	}
}
