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
import type { Collected, Commit, GitAuthor } from './collect.mts'
import { identify } from './identify.mts'

const MONA: GitAuthor = { name: 'Mona Lisa', email: 'mona@example.org', user: { id: 1001, login: 'mona', name: '\bMona Lisa ' } }
const OCTO: GitAuthor = { name: 'Octo Dev', email: 'octo@example.org', user: { id: 1003, login: 'octo-dev', name: 'Octo Dev' } }

const unlinked = (name: string, email = 'someone@laptop.local'): GitAuthor => ({ name, email, user: null })

const commit = (day: number, ...authors: GitAuthor[]): Commit => ({
  repo: 'vfox',
  oid: `c${day}`,
  date: `2024-01-0${day}T00:00:00.000Z`,
  title: 'fix',
  url: '',
  authors,
})

const history = (commits: Commit[], pulls: Collected['pulls'] = []): Collected => ({
  repositories: ['vfox'],
  commits,
  pulls,
  issues: [],
  releases: [],
})

/** A pull request by an account with the profile name Octo Dev, merged as a commit. */
const mergedPull = (mergeCommit: string, id: number, login: string): Collected['pulls'][number] => ({
  repo: 'vfox',
  number: 7,
  title: 'fix',
  url: '',
  date: '2024-01-01T00:00:00.000Z',
  merged: true,
  author: { type: 'User', login, id, name: 'Octo Dev' },
  association: 'NONE',
  mergeCommit,
  reviews: [],
  files: [],
})

/** Who each commit of a history is credited to, as "key login name kind". */
const credits = (collected: Collected, mailmap = ''): string[] =>
  identify(collected, mailmap, new Set()).map(({ person, kind }) => `${person.key} ${person.login ?? '-'} ${person.name} ${kind}`)

it('matches a commit without a linked account through its noreply address, whatever the case of the address', () => {
  const collected = history([
    commit(1, MONA),
    commit(2, unlinked('Grace H', '1004+grace-h@users.noreply.github.com')),
    commit(3, unlinked('mona on a laptop', '1001+Old-Login@Users.NoReply.GitHub.com')),
  ])

  expect(credits(collected)).toEqual(['1001 mona Mona Lisa commit', '1004 grace-h grace-h commit', '1001 mona Mona Lisa commit'])
})

it('gives an account that is only known from noreply addresses the login of its first commit, in any order of the commits', () => {
  const first = commit(1, unlinked('Grace', '1004+grace-h@users.noreply.github.com'))
  const renamed = commit(2, unlinked('Grace', '1004+grace-hopper@users.noreply.github.com'))

  expect(credits(history([first, renamed]))).toEqual(credits(history([renamed, first])))
  expect(credits(history([renamed, first]))[0]).toBe('1004 grace-h grace-h commit')
})

it.each([
  ['<1004+grace-h@users.noreply.github.com> <ml@laptop.local>', '1004 grace-h grace-h commit'],
  ['Mona L. <ml@laptop.local>', '~Mona L. - Mona L. commit'],
  ['Mona L. <mona@example.org> ML <ML@laptop.local>  # her laptop', '~Mona L. - Mona L. commit'],
  ['Mona L. <mona@example.org> someone else <ml@laptop.local>', '~ml - ml commit'],
  ['# Mona L. <ml@laptop.local>', '~ml - ml commit'],
])('follows the .mailmap line %j', (mailmap, credit) => {
  expect(credits(history([commit(1, unlinked('ml', 'ml@laptop.local'))]), mailmap)).toEqual([credit])
})

it('reads the noreply address of a commit before .mailmap', () => {
  const collected = history([commit(1, unlinked('Grace', '1004+grace-h@users.noreply.github.com'))])
  const mailmap = '<1001+mona@users.noreply.github.com> <1004+grace-h@users.noreply.github.com>'

  expect(credits(collected, mailmap)).toEqual(['1004 grace-h grace-h commit'])
})

it.each([
  ['their login', 'octo-dev'],
  ['their profile name', 'Octo Dev'],
  ['their name in another case and spacing', 'OCTODEV'],
])('takes a co-author line with %s for the author of the commit', (_, name) => {
  expect(credits(history([commit(1, OCTO, unlinked(name))]))).toEqual(['1003 octo-dev Octo Dev commit'])
})

it('takes an unlinked author with the name of the account that opened the merged pull request for that account', () => {
  const collected = history([commit(2, unlinked('Octo Dev')), commit(3, unlinked('Octo Dev'))], [mergedPull('c2', 1003, 'octo-dev')])

  expect(credits(collected)).toEqual(['1003 octo-dev Octo Dev pr', '1003 octo-dev Octo Dev commit', '~Octo Dev - Octo Dev commit'])
})

it('keeps a name apart from an account that is not on the commit, and from two accounts on it with that name', () => {
  const commits = [commit(2, MONA, unlinked('Octo Dev')), commit(3, OCTO, unlinked('Octo Dev'))]
  const collected = history(commits, [mergedPull('c3', 1009, 'octo-two')])

  expect(credits(collected)).toEqual([
    '1009 octo-two Octo Dev pr',
    '1001 mona Mona Lisa commit',
    '~Octo Dev - Octo Dev coAuthored',
    '1003 octo-dev Octo Dev commit',
    '~Octo Dev - Octo Dev coAuthored',
  ])
})

it('gives the rest a card by name, and nothing to a commit without one', () => {
  const collected = history([
    commit(1, unlinked('  Ada\u00a0 Lovelace\t', 'ada@example.org')),
    commit(2, unlinked('', 'nobody@example.org')),
    commit(3, unlinked('legacy', 'legacy@users.noreply.github.com')),
  ])

  expect(credits(collected)).toEqual(['~Ada Lovelace - Ada Lovelace commit', '~legacy - legacy commit'])
})

it('credits a co-author once, and not for a commit of their own', () => {
  const again = { ...OCTO, email: '1003+octo-dev@users.noreply.github.com' }
  const collected = history([commit(1, MONA, MONA, OCTO, again, unlinked('Ada'), unlinked('Ada'))])

  expect(credits(collected)).toEqual(['1001 mona Mona Lisa commit', '1003 octo-dev Octo Dev coAuthored', '~Ada - Ada coAuthored'])
})
