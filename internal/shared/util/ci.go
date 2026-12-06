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

import (
	"os"
	"strings"
)

var (
	ciTruthyEnvVars = []string{
		"CI",
		"CONTINUOUS_INTEGRATION",
	}

	ciPresenceEnvVars = []string{
		"GITHUB_ACTIONS",
		"GITLAB_CI",
		"BUILDKITE",
		"TF_BUILD",
		"TEAMCITY_VERSION",
		"TRAVIS",
		"CIRCLECI",
		"APPVEYOR",
		"BITBUCKET_BUILD_NUMBER",
		"JENKINS_URL",
		"DRONE",
		"HUDSON_URL",
		"GO_SERVER_URL",
		"CODEBUILD_BUILD_ID",
		// https://docs.gitlab.com/ci/variables/predefined_variables/
		"CI_PIPELINE_ID",
	}
)

// isCI checks if the current environment is CI.
func isCI() bool {
	for _, key := range ciTruthyEnvVars {
		if isTruthyEnv(os.Getenv(key)) {
			return true
		}
	}

	for _, key := range ciPresenceEnvVars {
		if os.Getenv(key) != "" {
			return true
		}
	}

	return false
}

// IsNonInteractiveTerminal checks if the current environment is non-interactive.
// Returns true if running in CI or if stdout is not a terminal (e.g., piped output).
func IsNonInteractiveTerminal() bool {
	if isCI() {
		return true
	}
	return !IsTTY()
}

func isTruthyEnv(value string) bool {
	normalized := strings.TrimSpace(strings.ToLower(value))
	switch normalized {
	case "", "0", "false", "no", "off":
		return false
	}
	return true
}
