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
import { recorded, responses } from './fixtures/recorded.mts'

it('reads every page of every repository', async () => {
  let requests = 0
  const collected = await collect((query, variables) => {
    requests++
    return recorded(query, variables)
  }, 'version-fox')

  expect(requests).toBe(responses.length)
  expect(collected.repositories).toEqual([
    'version-fox-plugins',
    'vfox',
    'vfox-nodejs',
    'vfox-plugin-template',
    'vfox-plugins',
    'vfox-plus',
  ])
  expect(collected.commits.map((commit) => `${commit.repo} ${commit.oid.slice(0, 2)}`)).toEqual([
    'vfox a5',
    'vfox a4',
    'vfox a3',
    'vfox a2',
    'vfox a1',
    'vfox-nodejs b1',
    'vfox-plugins c2',
    'vfox-plugins c1',
  ])
  expect(collected.issues.map((issue) => `${issue.repo}#${issue.number}`)).toEqual(['vfox#1', 'vfox#5', 'vfox-plugins#1'])
  expect(collected.releases.map((release) => release.tag)).toEqual(['v0.1.0', 'v0.2.0'])
})

it('reads the later pages of the reviews of a pull request, its merge commit, and its files in the core repository only', async () => {
  const { pulls } = await collect(recorded, 'version-fox')
  const docs = pulls.find((pull) => pull.repo === 'vfox' && pull.number === 2)!

  expect(docs.mergeCommit).toBe('a4'.padEnd(40, '0'))
  expect(docs.reviews.map((review) => review.author?.login)).toEqual(['mona', 'octo-dev', 'copilot-pull-request-reviewer', 'Talbot3'])
  expect(docs.files).toEqual(['docs/guides/configuration.md', 'docs/zh-hans/guides/configuration.md'])
  expect(pulls.find((pull) => pull.repo === 'vfox-nodejs')!.files).toEqual([])
})

it.each([
  ['Commits', 'vfox-nodejs'],
  ['PullRequests', 'vfox-nodejs'],
  ['Issues', 'vfox-nodejs'],
  ['Releases', 'vfox'],
])('stops when the answer to %s has no repository, as for one the token cannot read', async (operation, repo) => {
  const unreadable: typeof recorded = async (query, variables) => {
    const answer = await recorded<object>(query, variables)
    return (query.startsWith(`query ${operation}(`) && variables.repo === repo ? { repository: null } : answer) as never
  }

  await expect(collect(unreadable, 'version-fox')).rejects.toThrow(`GitHub returned no repository version-fox/${repo}`)
})

it('stops when a commit has more authors than the answer holds', async () => {
  const cut: typeof recorded = async (query, variables) => {
    const answer = await recorded<object>(query, variables)
    return JSON.parse(JSON.stringify(answer).replace('"totalCount":2', '"totalCount":101'))
  }

  await expect(collect(cut, 'version-fox')).rejects.toThrow(
    'Commit a500000000000000000000000000000000000000 of version-fox/vfox has more authors than one request returns',
  )
})
