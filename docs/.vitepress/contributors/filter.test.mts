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

import { expect, it } from 'vitest'
import { isAutomation, isExcluded, parseExclude } from './filter.mts'
import type { Person } from './identify.mts'

const account = (login: string, bot = false): Person => ({ key: login, login, name: login, bot, linked: true })

it.each([
  ['GitHub lists it as a bot', account('dependabot', true), true],
  ['its name ends in [bot]', account('github-actions[bot]'), true],
  ['it is on the list', account('Copilot'), true],
  ['it is on the list as an agent', account('ampagent'), true], ['it is on the list as an agent', account('copilot-swe-agent'), true],
  ['it is on the list, without an account', { key: '~Claude', name: 'Claude', bot: false, linked: false }, true],
  ['a person whose login contains "bot"', account('Talbot3'), false],
  ['a person whose login starts like an agent', account('claude-dev'), false],
  ['a person whose profile name is on the list', { ...account('cmartin'), name: 'Claude' }, false],
])('%s', (_, person, automation) => {
  expect(isAutomation(person)).toBe(automation)
})

it('leaves out the logins and names in exclude.txt, whatever their case', () => {
  const excluded = parseExclude('# People who asked to be left out.\n\nTalbot3\n ~ada lovelace  # by email\n')

  expect(isExcluded(account('talbot3'), excluded)).toBe(true)
  expect(isExcluded({ key: '~Ada Lovelace', name: 'Ada Lovelace', bot: false, linked: false }, excluded)).toBe(true)
  expect(isExcluded(account('mona'), excluded)).toBe(false)
})
