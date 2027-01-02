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

import { describe, expect, it } from 'vitest'
import { arrange, parseView, toQuery } from './view.mts'
import type { View } from './view.mts'
import type { ListEntry } from './text.mts'

const entry = (no: number, name: string, more: Partial<ListEntry> = {}): ListEntry => ({
  no,
  name,
  title: 'scout',
  since: '2024-01-01',
  repos: ['vfox'],
  check: 'VF-0000-0000',
  ...more,
})

const HAN = entry(1, 'Han Li', { login: 'aooohan', title: 'nine-tailed-fox', since: '2023-12-09', repos: ['vfox', 'vfox-java'] })
const JEROME = entry(2, 'Jérôme', { login: 'jp-01', title: 'trail-maker', since: '2024-01-02', repos: ['vfox-nodejs'] })
const CHEN = entry(3, '陈一', { login: 'Zed', since: '2024-01-02' })
/** Found late: the highest number, for a first contribution before the others. */
const JAY = entry(10, 'jay', { since: '2023-12-01' })
const EVERYONE = [HAN, JEROME, CHEN, JAY]

const DEFAULT: View = { query: '', title: '', sort: 'number' }
const names = (view: Partial<View>, lang = 'en') => arrange(EVERYONE, { ...DEFAULT, ...view }, lang).map(({ name }) => name)

describe('search', () => {
  it.each([
    ['a name', 'han', ['Han Li']],
    ['a login', 'JP-01', ['Jérôme']],
    ['a login with its @', '@aooohan', ['Han Li']],
    ['a repository', 'vfox-java', ['Han Li']],
    ['a title in English', 'nine-tailed', ['Han Li']],
    ['a title in Chinese', '斥候', ['陈一', 'jay']],
    ['a name without its accent', 'jerome', ['Jérôme']],
    ['words in any order', ' java\tli', ['Han Li']],
    ['words of which one matches nothing', 'han nodejs', []],
    ['signs that mean something in a pattern', '.*', []],
    ['spaces only', '   ', ['Han Li', 'Jérôme', '陈一', 'jay']],
  ])('finds people by %s', (_, query, found) => {
    expect(names({ query })).toEqual(found)
    expect(names({ query }, 'zh-Hans')).toEqual(found)
  })

  it('looks only at people with the chosen title', () => {
    expect(names({ title: 'scout' })).toEqual(['陈一', 'jay'])
    expect(names({ title: 'scout', query: 'zed' })).toEqual(['陈一'])
    expect(names({ title: 'keen-eye' })).toEqual([])
  })
})

describe('sort', () => {
  it('puts the latest newcomer first, and of one day the higher number', () => {
    expect(names({ sort: 'newest' })).toEqual(['陈一', 'Jérôme', 'Han Li', 'jay'])
  })

  it('sorts names as the language of the page does, whatever their case', () => {
    expect(names({ sort: 'name' })).toEqual(['Han Li', 'jay', 'Jérôme', '陈一'])
    expect(names({ sort: 'name' }, 'zh-Hans')).toEqual(['陈一', 'Han Li', 'jay', 'Jérôme'])
  })

  it('keeps the order by number for people with the same name, and leaves the list it was given alone', () => {
    const twins = [entry(8, 'Alex'), entry(5, 'Alex')]

    expect(arrange(twins, { ...DEFAULT, sort: 'name' }, 'en').map(({ no }) => no)).toEqual([5, 8])
    expect(twins.map(({ no }) => no)).toEqual([8, 5])
  })
})

describe('the address of a view', () => {
  it.each<[string, View]>([
    ['', DEFAULT],
    ['?title=scout', { ...DEFAULT, title: 'scout' }],
    ['?q=%E6%96%A5%E5%80%99+a%26b&title=keen-eye&sort=newest', { query: '斥候 a&b', title: 'keen-eye', sort: 'newest' }],
  ])('writes and reads %s', (query, view) => {
    expect(toQuery('', view)).toBe(query)
    expect(parseView(query)).toEqual(view)
  })

  it('reads an unknown title or order as the default', () => {
    expect(parseView('?title=king&sort=commits')).toEqual(DEFAULT)
    expect(parseView('?title=toString')).toEqual(DEFAULT)
  })

  it('leaves out spaces around the search', () => {
    expect(toQuery('', { ...DEFAULT, query: ' han li ' })).toBe('?q=han+li')
    expect(toQuery('?q=han', { ...DEFAULT, query: ' ' })).toBe('')
  })

  it('leaves the other parameters of the address alone', () => {
    expect(toQuery('?utm_source=x&title=scout', DEFAULT)).toBe('?utm_source=x')
  })
})
