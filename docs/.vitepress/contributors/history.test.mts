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
import { docsOnly, firstReleases, parseLog } from './history.mts'
import { LOG } from './fixtures/recorded.mts'

const short = (oid: string): string => oid.slice(0, 2)

it('reads the parents and the changed files of each commit', () => {
  const commits = parseLog(LOG)

  expect(commits.map((commit) => [short(commit.oid), commit.parents.map(short), commit.files.length])).toEqual([
    ['a5', ['a4'], 1],
    ['a4', ['a3'], 2],
    ['a3', ['a2'], 1],
    ['a2', ['a1'], 2],
    ['a1', [], 2],
  ])
})

it('counts a commit as docs when it changes nothing but the docs site and Markdown files', () => {
  const commits = [
    { oid: 'site', parents: [], files: ['docs/guides/faq.md', 'docs/.vitepress/zh.ts'] },
    { oid: 'readme', parents: [], files: ['README.md', 'README_CN.md'] },
    { oid: 'code and docs', parents: [], files: ['internal/env/env.go', 'docs/guides/faq.md'] },
    { oid: 'merge', parents: ['site', 'readme'], files: [] },
  ]

  expect([...docsOnly(commits)]).toEqual(['site', 'readme'])
})

it('finds the first release that contains a commit', () => {
  const releases = [
    { tag: 'v0.1.0', oid: 'a2'.padEnd(40, '0') },
    { tag: 'v0.2.0', oid: 'a4'.padEnd(40, '0') },
    { tag: 'v0.2.1', oid: 'not in the clone' },
  ]

  const shipped = firstReleases(parseLog(LOG), releases)

  expect([...shipped].map(([oid, tag]) => [short(oid), tag])).toEqual([
    ['a2', 'v0.1.0'],
    ['a1', 'v0.1.0'],
    ['a4', 'v0.2.0'],
    ['a3', 'v0.2.0'],
  ])
})
