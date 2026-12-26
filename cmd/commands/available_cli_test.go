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
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAvailableLongShowsRegistryDescriptions(t *testing.T) {
	registry := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/index.json" {
			http.NotFound(w, r)
			return
		}
		fmt.Fprint(w, `[
			{"name":"alpha","homepage":"https://example.test/alpha","desc":"  SDK\n manager\u0000for\talpha  "},
			{"name":"beta","homepage":"https://example.test/beta","desc":" \n "},
			{"name":"gamma","homepage":"https://example.test/gamma","desc":"Help for <name> and the </> closing tag"},
			{"name":"delta","homepage":"https://example.test/delta","desc":"plain <red>RED</> end"}
		]`)
	}))
	defer registry.Close()

	fixture := newCLIFixtureWithoutRegistryGuard(t, false)
	fixture.writeUserConfig(t, "registry:\n  address: "+registry.URL+"\n")
	short := fixture.run(t, "available").mustSucceed(t, "available").output()
	long := fixture.run(t, "available", "--long").mustSucceed(t, "available --long").output()

	short = colorSequence.ReplaceAllString(short, "")
	long = colorSequence.ReplaceAllString(long, "")

	const url = "https://example.test/alpha"
	const gammaURL = "https://example.test/gamma"
	const deltaURL = "https://example.test/delta"
	mustContain(t, "available output", short, url, "https://example.test/beta", gammaURL, deltaURL)
	want := strings.NewReplacer(
		url, url+"  SDK manager for alpha",
		gammaURL, gammaURL+"  Help for <name> and the </> closing tag",
		deltaURL, deltaURL+"  plain <red>RED</> end",
	).Replace(short)
	if long != want {
		t.Errorf("available --long output = %q, want %q", long, want)
	}
}
