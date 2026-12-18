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

import { readFileSync } from 'node:fs'
import type { Graphql } from '../github.mts'

interface Recorded {
  operation: string
  variables: Record<string, unknown>
  response: { data: unknown }
}

/** GraphQL answers in the shape the GitHub API gives them, for a small organization. */
export const responses: Recorded[] = JSON.parse(readFileSync(new URL('./responses.json', import.meta.url), 'utf8'))

const sorted = (variables: Record<string, unknown>): string => JSON.stringify(Object.entries(variables).sort())

/** Answers a request with the response recorded for its operation and variables. */
export const recorded: Graphql = async function recorded<T>(query: string, variables: Record<string, unknown>): Promise<T> {
  const operation = /^query (\w+)/.exec(query)?.[1]
  const match = responses.find((response) => response.operation === operation && sorted(response.variables) === sorted(variables))
  if (!match) throw new Error(`No recorded response for ${operation} ${JSON.stringify(variables)}`)
  return match.response.data as T
}

/** What `git log` prints for the core repository of that organization (see LOG_ARGUMENTS). */
export const LOG = [
  ['a5', 'a4', 'internal/shell/powershell.go'],
  ['a4', 'a3', 'docs/guides/configuration.md', 'docs/zh-hans/guides/configuration.md'],
  ['a3', 'a2', 'internal/toolset/file_record.go'],
  ['a2', 'a1', 'go.mod', 'go.sum'],
  ['a1', '', 'README.md', 'main.go'],
]
  .map(([oid, parent, ...files]) => `\0${oid.padEnd(40, '0')} ${parent && parent.padEnd(40, '0')}\n\n${files.join('\n')}\n`)
  .join('')
