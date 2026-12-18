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

import { CORE } from './collect.mts'
import type { Collected } from './collect.mts'
import { isAutomation, isExcluded, parseExclude } from './filter.mts'
import { docsOnly, firstReleases } from './history.mts'
import type { CoreCommit } from './history.mts'
import { idOf, identify } from './identify.mts'
import type { Contribution } from './identify.mts'
import { NAMED_REPOS, contributor } from './model.mts'
import type { Contributor } from './model.mts'
import { assign, startingNumbers } from './number.mts'
import type { Numbers } from './number.mts'

export interface Sources {
  collected: Collected
  /** The commits of the core repository, from its local clone. */
  history: CoreCommit[]
  mailmap: string
  exclude: string
  /** The reviewed first list of numbers, from git. */
  seed: Numbers
  /** The numbers the site has published, or null on the first deployment. */
  published: Numbers | null
}

/** The contributions of each person who gets a card, the people in order of their first contribution. */
function byPerson(contributions: Contribution[], excluded: ReadonlySet<string>): Contribution[][] {
  const people = new Map<string, Contribution[]>()
  for (const contribution of contributions) {
    const { person } = contribution
    if (isAutomation(person) || isExcluded(person, excluded)) continue
    const theirs = people.get(person.key)
    if (theirs) theirs.push(contribution)
    else people.set(person.key, [contribution])
  }
  // Two first contributions on the same instant are ordered by ID.
  return [...people.values()].sort(([a], [b]) => (a.date < b.date ? -1 : a.date > b.date ? 1 : idOf(a.person) < idOf(b.person) ? -1 : 1))
}

/**
 * Everyone with a card, in order of their numbers, and all numbers given so
 * far. A person who has left, or whose records are gone, keeps the number.
 */
export function contributors(sources: Sources): { contributors: Contributor[]; numbers: Numbers } {
  const { collected, history } = sources
  const missing = NAMED_REPOS.filter((repo) => !collected.repositories.includes(repo))
  if (missing.length > 0) throw new Error(`The list of repositories from GitHub has no ${missing.join(', ')}`)
  const people = byPerson(identify(collected, sources.mailmap, docsOnly(history)), parseExclude(sources.exclude))
  const numbers = assign(
    startingNumbers(sources.seed, sources.published),
    people.map(([first]) => first.person.key),
  )
  const shipped = firstReleases(history, collected.releases)
  const firstReleaseOf = (contributions: Contribution[]): string | undefined => {
    const tags = new Set(contributions.map((contribution) => contribution.repo === CORE && shipped.get(contribution.ref)))
    return collected.releases.find((release) => tags.has(release.tag))?.tag
  }
  return {
    contributors: people
      .map((contributions) => {
        const { person } = contributions[0]
        return contributor(person, contributions, numbers.get(person.key)!, firstReleaseOf(contributions))
      })
      .sort((a, b) => a.no - b.no),
    numbers,
  }
}
