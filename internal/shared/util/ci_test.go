// Copyright 2026 Han Li and contributors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//   http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package util

import "testing"

func TestIsCI(t *testing.T) {
	allEnvVars := append([]string{}, ciTruthyEnvVars...)
	allEnvVars = append(allEnvVars, ciPresenceEnvVars...)

	testCases := []struct {
		name string
		env  map[string]string
		want bool
	}{
		{
			name: "ci_true",
			env: map[string]string{
				"CI": "true",
			},
			want: true,
		},
		{
			name: "ci_false",
			env: map[string]string{
				"CI": "false",
			},
			want: false,
		},
		{
			name: "ci_numeric",
			env: map[string]string{
				"CI": "1",
			},
			want: true,
		},
		{
			name: "continuous_integration_truthy",
			env: map[string]string{
				"CI":                     "0",
				"CONTINUOUS_INTEGRATION": "yes",
			},
			want: true,
		},
		{
			name: "github_actions",
			env: map[string]string{
				"CI":             "",
				"GITHUB_ACTIONS": "true",
			},
			want: true,
		},
		{
			name: "jenkins_url",
			env: map[string]string{
				"CI":          "0",
				"JENKINS_URL": "http://jenkins.example",
			},
			want: true,
		},
		{
			name: "no_indicators",
			env:  map[string]string{},
			want: false,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			for _, key := range allEnvVars {
				t.Setenv(key, "")
			}
			for key, value := range tc.env {
				t.Setenv(key, value)
			}

			if got := isCI(); got != tc.want {
				t.Fatalf("IsCI() = %v, want %v", got, tc.want)
			}
		})
	}
}
