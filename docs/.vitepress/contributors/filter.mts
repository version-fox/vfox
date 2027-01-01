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

import { idOf } from './identify.mts'
import type { Person } from './identify.mts'

const BOT_SUFFIX = '[bot]'

/** Automation accounts that GitHub lists as regular users. Whole names, in lower case. */
const AUTOMATION = new Set(['ampagent', 'claude', 'copilot', 'copilot-swe-agent'])

/** Bots and agents get no card. Whole names only, never substrings: Talbot3 is a person. */
export function isAutomation(person: Person): boolean {
  const name = (person.login ?? person.name).toLowerCase()
  return person.bot || name.endsWith(BOT_SUFFIX) || AUTOMATION.has(name)
}

/** Reads exclude.txt: one login or ~name per line, and # starts a comment. */
export function parseExclude(text: string): Set<string> {
  return new Set(
    text
      .split('\n')
      .map((line) => line.replace(/#.*/, '').trim().toLowerCase())
      .filter((line) => line),
  )
}

export const isExcluded = (person: Person, excluded: ReadonlySet<string>): boolean => excluded.has(idOf(person).toLowerCase())
