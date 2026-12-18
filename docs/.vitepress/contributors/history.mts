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

import type { Release } from './collect.mts'

/** A commit of the core repository, as the local clone has it. */
export interface CoreCommit {
  oid: string
  parents: string[]
  files: string[]
}

/** The arguments of the `git log` whose output parseLog reads. */
export const LOG_ARGUMENTS = ['log', '--all', '--no-renames', '--name-only', '--format=%x00%H %P']

export function parseLog(log: string): CoreCommit[] {
  return log
    .split('\0')
    .filter((entry) => entry.trim())
    .map((entry) => {
      const [first, ...files] = entry.split('\n')
      const [oid, ...parents] = first.trim().split(' ')
      return { oid, parents, files: files.filter((file) => file) }
    })
}

export const isDocsPath = (path: string): boolean => path.startsWith('docs/') || path.endsWith('.md')

/** The commits that change nothing but the docs site and Markdown files. */
export function docsOnly(commits: CoreCommit[]): Set<string> {
  return new Set(commits.filter((commit) => commit.files.length > 0 && commit.files.every(isDocsPath)).map((commit) => commit.oid))
}

/** For each commit, the first of the releases (given oldest first) that contains it. */
export function firstReleases(commits: CoreCommit[], releases: Release[]): Map<string, string> {
  const parents = new Map(commits.map((commit) => [commit.oid, commit.parents]))
  const shipped = new Map<string, string>()
  for (const release of releases) {
    const pending = [release.oid]
    for (let oid = pending.pop(); oid !== undefined; oid = pending.pop()) {
      if (shipped.has(oid) || !parents.has(oid)) continue
      shipped.set(oid, release.tag)
      pending.push(...parents.get(oid)!)
    }
  }
  return shipped
}
