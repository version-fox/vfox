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
import { checkTexts, fill, writer } from './text.mts'
import type { ListEntry } from './text.mts'

const HAN: ListEntry = {
  no: 1,
  name: 'Han Li',
  login: 'aooohan',
  title: 'nine-tailed-fox',
  since: '2023-12-09',
  repos: Array(28).fill('vfox'),
  check: 'VF-0020-PVGR',
}

it.each([
  [
    'en',
    'Han Li, contributor No. 0001, Nine-Tailed Fox, since December 2023, 28 repositories',
    'since Dec 2023 · 28 repositories',
  ],
  ['zh-Hans', 'Han Li，第 0001 号贡献者，九尾狐，2023 年 12 月起，28 个仓库', '2023 年 12 月起 · 28 个仓库'],
])('writes the text version and the line of a card in %s', (lang, text, line) => {
  const write = writer(lang)

  expect(fill(write.describe(HAN), { name: HAN.name })).toBe(text)
  expect(write.line(HAN)).toBe(line)
})

it('counts a single repository in the singular, and keeps a first day of a month in that month', () => {
  const entry: ListEntry = { ...HAN, no: 12345, title: 'scout', since: '2024-03-01', repos: ['vfox'] }

  expect(writer('en').describe(entry)).toBe('{name}, contributor No. 12345, Scout, since March 2024, 1 repository')
  expect(writer('zh-Hans').describe(entry)).toBe('{name}，第 12345 号贡献者，斥候，2024 年 3 月起，1 个仓库')
})

it('has every text in both languages', () => {
  expect(() => checkTexts()).not.toThrow()
})

it('stops the build when a text is missing from one language', () => {
  const texts = { en: { count: '', empty: '' }, zh: { count: '' } }

  expect(() => checkTexts(texts)).toThrow('Contributors page: the zh texts have no empty')
})
