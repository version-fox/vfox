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

package util

import "testing"

func TestCompareVersion(t *testing.T) {
	type args struct {
		v1 string
		v2 string
	}
	tests := []struct {
		name string
		args args
		want int
	}{
		{
			name: "v1 > v2",
			args: args{
				v1: "1.0.0",
				v2: "0.0.1",
			},
			want: 1,
		},
		{
			name: "v1 > v2",
			args: args{
				v1: "0.2.3",
				v2: "0.2.1",
			},
			want: 1,
		},
		{
			name: "v1 > v2",
			args: args{
				v1: "3.2.0",
				v2: "1.2.1",
			},
			want: 1,
		},
		{
			name: "v1 < v2",
			args: args{
				v1: "0.0.1",
				v2: "1.0.0",
			},
			want: -1,
		},
		{
			name: "v1 < v2",
			args: args{
				v1: "0.1.1",
				v2: "0.2.0",
			},
			want: -1,
		},
		{
			name: "v1 = v2",
			args: args{
				v1: "1.0.0",
				v2: "1.0.0",
			},
			want: 0,
		},
		{
			name: "pre-release suffix on the last part",
			args: args{
				v1: "1.2.3-rc1",
				v2: "1.2.2",
			},
			want: 1,
		},
		{
			name: "build metadata suffix",
			args: args{
				v1: "1.10.0+build5",
				v2: "1.9.0",
			},
			want: 1,
		},
		{
			name: "leading v prefix",
			args: args{
				v1: "v2.0.0",
				v2: "1.5.0",
			},
			want: 1,
		},
		{
			name: "leading v on both",
			args: args{
				v1: "v1.0.0",
				v2: "v1.0.0",
			},
			want: 0,
		},
		{
			name: "rc1 is older than its release",
			args: args{
				v1: "1.2.3-rc1",
				v2: "1.2.3",
			},
			want: -1,
		},
		{
			name: "release is newer than rc1",
			args: args{
				v1: "1.2.3",
				v2: "1.2.3-rc1",
			},
			want: 1,
		},
		{
			name: "dotted rc is older than its release",
			args: args{
				v1: "1.2.3-rc.1",
				v2: "1.2.3",
			},
			want: -1,
		},
		{
			name: "dotted beta is older than its release",
			args: args{
				v1: "1.2.3-beta.2",
				v2: "1.2.3",
			},
			want: -1,
		},
		{
			name: "release is newer than a dotted pre-release",
			args: args{
				v1: "1.2.3",
				v2: "1.2.3-rc.1",
			},
			want: 1,
		},
		{
			name: "build metadata with a dot is ignored",
			args: args{
				v1: "1.2.3+build.5",
				v2: "1.2.3",
			},
			want: 0,
		},
		{
			name: "build metadata without a dot is ignored",
			args: args{
				v1: "1.2.3+build5",
				v2: "1.2.3",
			},
			want: 0,
		},
		{
			name: "build metadata on a pre-release is ignored",
			args: args{
				v1: "1.2.3-rc.1+build.7",
				v2: "1.2.3-rc.1",
			},
			want: 0,
		},
		{
			name: "rc1 is older than rc2",
			args: args{
				v1: "1.2.3-rc1",
				v2: "1.2.3-rc2",
			},
			want: -1,
		},
		{
			name: "rc.1 is older than rc.2",
			args: args{
				v1: "1.2.3-rc.1",
				v2: "1.2.3-rc.2",
			},
			want: -1,
		},
		{
			name: "rc.2 is older than rc.10",
			args: args{
				v1: "1.2.3-rc.2",
				v2: "1.2.3-rc.10",
			},
			want: -1,
		},
		{
			name: "alpha is older than beta",
			args: args{
				v1: "1.2.3-alpha",
				v2: "1.2.3-beta",
			},
			want: -1,
		},
		{
			name: "numeric identifier is older than text",
			args: args{
				v1: "1.2.3-1",
				v2: "1.2.3-alpha",
			},
			want: -1,
		},
		{
			name: "fewer identifiers is older",
			args: args{
				v1: "1.2.3-alpha",
				v2: "1.2.3-alpha.1",
			},
			want: -1,
		},
		{
			name: "equal pre-releases",
			args: args{
				v1: "1.2.3-rc.1",
				v2: "1.2.3-rc.1",
			},
			want: 0,
		},
		{
			name: "pre-release of a higher version is newer than a lower release",
			args: args{
				v1: "1.2.4-rc.1",
				v2: "1.2.3",
			},
			want: 1,
		},
		{
			name: "a 1.1.0 release satisfies a 1.1.0-rc.1 minimum",
			args: args{
				v1: "1.1.0-rc.1",
				v2: "1.1.0",
			},
			want: -1,
		},
		{
			name: "rc1 without a hyphen is older than its release",
			args: args{
				v1: "1.2.3rc1",
				v2: "1.2.3",
			},
			want: -1,
		},
		{
			name: "release is newer than rc1 without a hyphen",
			args: args{
				v1: "1.2.3",
				v2: "1.2.3rc1",
			},
			want: 1,
		},
		{
			name: "beta without a hyphen is older than its release",
			args: args{
				v1: "1.2.3beta",
				v2: "1.2.3",
			},
			want: -1,
		},
		{
			name: "a1 without a hyphen is older than its release",
			args: args{
				v1: "1.2.3a1",
				v2: "1.2.3",
			},
			want: -1,
		},
		{
			name: "tilde pre-release is older than its release",
			args: args{
				v1: "1.2.3~rc1",
				v2: "1.2.3",
			},
			want: -1,
		},
		{
			name: "pre-release on a short core is older than its release",
			args: args{
				v1: "1.2rc1",
				v2: "1.2.0",
			},
			want: -1,
		},
		{
			name: "rc1 without a hyphen is older than rc2",
			args: args{
				v1: "1.2.3rc1",
				v2: "1.2.3rc2",
			},
			want: -1,
		},
		{
			name: "rc1 with and without a hyphen are equal",
			args: args{
				v1: "1.2.3rc1",
				v2: "1.2.3-rc1",
			},
			want: 0,
		},
		{
			name: "build metadata on a hyphenless pre-release is ignored",
			args: args{
				v1: "1.2.3rc1+build.5",
				v2: "1.2.3rc1",
			},
			want: 0,
		},
		{
			name: "hyphenless pre-release of a higher version is newer than a lower release",
			args: args{
				v1: "1.2.4rc1",
				v2: "1.2.3",
			},
			want: 1,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := CompareVersion(test.args.v1, test.args.v2); got != test.want {
				t.Errorf("CompareVersion() = %v, want %v", got, test.want)
			}
		})
	}
}
