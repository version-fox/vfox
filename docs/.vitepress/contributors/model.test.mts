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
import { AREAS, areaOf, checkCode, titleOf } from './model.mts'
import type { Area } from './model.mts'

const weights = (some: Partial<Record<Area, number>>): Record<Area, number> =>
  Object.fromEntries(AREAS.map((area) => [area, some[area] ?? 0])) as Record<Area, number>

it.each([
  ['commit', 'vfox', false, 'core'],
  ['pr', 'vfox', true, 'docs'],
  ['coAuthored', 'vfox-nodejs', false, 'plugins'],
  ['commit', 'vfox-plugins', false, 'registry'],
  ['commit', 'version-fox-plugins', false, 'registry'],
  ['pr', 'vfox-plus', false, 'tools'],
  ['commit', 'vfox-plugin-template', false, 'tools'],
  ['commit', 'homebrew-tap', false, 'tools'],
  ['issue', 'vfox', false, 'issues'],
  ['review', 'vfox-nodejs', false, 'reviews'],
] as const)('counts a %s in %s (docs only: %s) as %s', (kind, repo, docs, area) => {
  expect(areaOf({ kind, repo, docs })).toBe(area)
})

it.each([
  ['the area with the most work', { core: 3, issues: 5 }, 'scout'],
  ['the area listed first when two have the same work', { plugins: 6, docs: 6, core: 2 }, 'trail-maker'],
  ['the area listed first, however the tie is written', { reviews: 4, issues: 4 }, 'scout'],
  ['Nine-Tailed Fox for five areas with 5% each', { core: 80, plugins: 5, registry: 5, docs: 5, tools: 5 }, 'nine-tailed-fox'],
  ['no Nine-Tailed Fox when the fifth area is under 5%', { core: 81, plugins: 5, registry: 5, docs: 5, tools: 4 }, 'den-architect'],
] as const)('gives %s', (_, some, title) => {
  expect(titleOf(weights(some))).toBe(title)
})

it('writes the check code of card No. 0001 as the design has it', () => {
  expect(checkCode(1, 'aooohan', '2023-12-09', '221cf64f94ee46bc092f690ae75b24e3cb89a489')).toBe('VF-0020-PVGR')
})
