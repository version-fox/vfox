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
import { collect } from './collect.mts'
import { contributors } from './contributors.mts'
import type { Sources } from './contributors.mts'
import { LOG, recorded } from './fixtures/recorded.mts'
import { parseLog } from './history.mts'
import { serialize } from './number.mts'

async function sources(changes: Partial<Sources> = {}): Promise<Sources> {
  return {
    collected: await collect(recorded, 'version-fox'),
    history: parseLog(LOG),
    mailmap: '',
    exclude: '',
    seed: new Map(),
    published: null,
    ...changes,
  }
}

it('numbers people by their first contribution, and leaves out bots and agents', async () => {
  const result = contributors(await sources())

  expect(result.contributors.map((person) => [person.no, person.id, person.title, person.since])).toEqual([
    [1, 'mona', 'den-architect', '2023-12-09'],
    [2, 'talbot3', 'keen-eye', '2023-12-21'],
    [3, 'octo-dev', 'trail-maker', '2024-01-04'],
    [4, 'grace-h', 'den-architect', '2024-03-05'],
    [5, '~Ada Lovelace', 'den-architect', '2024-03-05'],
  ])
  expect(serialize(result.numbers)).toBe(
    '[{"no":1,"account":1001},{"no":2,"account":1002},{"no":3,"account":1003},{"no":4,"account":1004},{"no":5,"name":"Ada Lovelace"}]\n',
  )
})

it('describes a person in the data model of the design', async () => {
  const [mona, , octo] = contributors(await sources()).contributors

  expect(mona).toEqual({
    id: 'mona',
    login: 'mona',
    name: 'Mona Lisa',
    no: 1,
    title: 'den-architect',
    maintainer: true,
    since: '2023-12-09',
    first: {
      kind: 'commit',
      repo: 'vfox',
      url: 'https://github.com/version-fox/vfox/commit/a100000000000000000000000000000000000000',
      title: 'Initial commit',
    },
    firstRelease: 'v0.1.0',
    counts: { commits: 1, coAuthored: 1, prs: 0, merged: 0, reviews: 1, issues: 1 },
    areas: { core: 37.5, registry: 25, issues: 12.5, reviews: 25 },
    repos: [
      ['vfox', 2],
      ['vfox-plugins', 2],
    ],
    months: { '2023-12': 3, '2024-02': 2, '2024-04': 3 },
    check: 'VF-0020-QKXZ',
  })
  expect(octo).toMatchObject({
    maintainer: false,
    first: { kind: 'pr', repo: 'vfox-nodejs' },
    firstRelease: 'v0.2.0',
    counts: { commits: 2, coAuthored: 1, prs: 2, merged: 2, reviews: 0, issues: 0 },
    areas: { core: 14.3, plugins: 42.9, docs: 42.8 },
  })
})

it('writes the same files when GitHub returns the same history in another order', async () => {
  const original = await sources()
  const { collected } = await sources()
  collected.commits.reverse()
  collected.pulls.reverse().forEach((pull) => pull.reviews.reverse())
  collected.issues.reverse()

  expect(JSON.stringify(contributors({ ...original, collected }))).toBe(JSON.stringify(contributors(original)))
})

it('keeps every published number: for people who left, for records that are gone, and before newcomers', async () => {
  const published = new Map([
    ['1003', 1],
    ['1002', 2],
    ['4242', 3],
  ])

  const result = contributors(await sources({ published, exclude: 'Talbot3\n' }))

  expect(result.contributors.map((person) => [person.no, person.id])).toEqual([
    [1, 'octo-dev'],
    [4, 'mona'],
    [5, 'grace-h'],
    [6, '~Ada Lovelace'],
  ])
  expect([...result.numbers].slice(0, 3)).toEqual([...published])
})

it('stops when the list of repositories lacks one that the areas name', async () => {
  const incomplete = await sources()
  incomplete.collected.repositories = ['vfox', 'vfox-nodejs']

  expect(() => contributors(incomplete)).toThrow(
    'The list of repositories from GitHub has no vfox-plugins, version-fox-plugins, vfox-plus, vfox-plugin-template',
  )
})

it('shows no login for an account that GitHub no longer links, and calls only owners and members maintainers', async () => {
  const history = await sources()
  history.collected.issues.push({ ...history.collected.issues[0], number: 9, association: 'COLLABORATOR' })

  const people = contributors(history).contributors

  expect(people.map((person) => [person.id, person.login, person.maintainer])).toEqual([
    ['mona', 'mona', true],
    ['talbot3', 'Talbot3', false],
    ['octo-dev', 'octo-dev', false],
    ['grace-h', undefined, false],
    ['~Ada Lovelace', undefined, false],
  ])
})
