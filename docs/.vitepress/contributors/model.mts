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

import { createHash } from 'node:crypto'
import { CORE } from './collect.mts'
import { idOf } from './identify.mts'
import type { Contribution, Kind, Person } from './identify.mts'

/** In the order of the title table of the design, which is also the order that settles a tie. */
export const AREAS = ['core', 'plugins', 'registry', 'docs', 'tools', 'issues', 'reviews'] as const
export type Area = (typeof AREAS)[number]

export type Title = 'den-architect' | 'trail-maker' | 'map-keeper' | 'trail-guide' | 'toolsmith' | 'scout' | 'keen-eye' | 'nine-tailed-fox'

export interface Contributor {
  /** The login in lower case, or "~name" for commits without an account. */
  id: string
  /** As GitHub spells it. Missing when GitHub no longer links the account, so that nothing points at its profile. */
  login?: string
  /** The profile name, or the login. */
  name: string
  /** The card number, which never changes. */
  no: number
  title: Title
  maintainer: boolean
  /** The date of the first contribution. */
  since: string
  first: { kind: 'commit' | 'pr' | 'review' | 'issue'; repo: string; url: string; title: string }
  /** The first vfox release that shipped their work. */
  firstRelease?: string
  counts: { commits: number; coAuthored: number; prs: number; merged: number; reviews: number; issues: number }
  /** Where the weighted work went, in percent. Sums to 100. */
  areas: Partial<Record<Area, number>>
  /** Largest first. */
  repos: [repo: string, count: number][]
  /** Weighted work by month, as in "2024-03": 7. */
  months: Record<string, number>
  /** As in "VF-0020-PVGR". */
  check: string
}

const WEIGHTS: Record<Kind, number> = { commit: 3, pr: 3, coAuthored: 2, review: 2, issue: 1 }

const TITLES: Record<Area, Title> = {
  core: 'den-architect',
  plugins: 'trail-maker',
  registry: 'map-keeper',
  docs: 'trail-guide',
  tools: 'toolsmith',
  issues: 'scout',
  reviews: 'keen-eye',
}

const REGISTRY_REPOS = ['vfox-plugins', 'version-fox-plugins']
const TOOL_REPOS = ['vfox-plus', 'vfox-plugin-template']
const PLUGIN_PREFIX = 'vfox-'

/** The repositories named here. A list of repositories without one of them is not the whole organization. */
export const NAMED_REPOS = [CORE, ...REGISTRY_REPOS, ...TOOL_REPOS]

const NINE_TAILS_AREAS = 5
const NINE_TAILS_SHARE = 5

const CHECK_ALPHABET = '0123456789ABCDEFGHJKMNPQRSTVWXYZ'
const CHECK_FIRST_YEAR = 2023

export function areaOf({ kind, repo, docs }: Pick<Contribution, 'kind' | 'repo' | 'docs'>): Area {
  if (kind === 'issue') return 'issues'
  if (kind === 'review') return 'reviews'
  if (repo === CORE) return docs ? 'docs' : 'core'
  if (REGISTRY_REPOS.includes(repo)) return 'registry'
  return repo.startsWith(PLUGIN_PREFIX) && !TOOL_REPOS.includes(repo) ? 'plugins' : 'tools'
}

/**
 * The title of the area with the most weighted work, or Nine-Tailed Fox for
 * work spread over five or more areas. Two areas with the same weight go to the
 * one that comes first in AREAS, so the same history always gives the same title.
 */
export function titleOf(weights: Record<Area, number>): Title {
  const total = AREAS.reduce((sum, area) => sum + weights[area], 0)
  const wide = AREAS.filter((area) => weights[area] * 100 >= NINE_TAILS_SHARE * total)
  if (wide.length >= NINE_TAILS_AREAS) return 'nine-tailed-fox'
  return TITLES[AREAS.reduce((best, area) => (weights[area] > weights[best] ? area : best))]
}

/** Percentages with one decimal that sum to exactly 100: the tenths that rounding down leaves over go to the largest remainders. */
function shares(weights: Record<Area, number>): Partial<Record<Area, number>> {
  const total = AREAS.reduce((sum, area) => sum + weights[area], 0)
  const tenths = new Map(AREAS.map((area) => [area, Math.floor((weights[area] * 1000) / total)]))
  const left = 1000 - [...tenths.values()].reduce((sum, value) => sum + value, 0)
  const byRemainder = [...AREAS].sort((a, b) => ((weights[b] * 1000) % total) - ((weights[a] * 1000) % total))
  for (const area of byRemainder.slice(0, left)) tenths.set(area, tenths.get(area)! + 1)
  return Object.fromEntries(AREAS.filter((area) => weights[area] > 0).map((area) => [area, tenths.get(area)! / 10]))
}

/**
 * 40 bits as 8 Crockford base32 characters: the card number (14 bits), the
 * month of the first contribution counted from January 2023 (10 bits), and the
 * first 16 bits of SHA-256("number:id:first contribution").
 */
export function checkCode(no: number, id: string, since: string, ref: string): string {
  const month = (Number(since.slice(0, 4)) - CHECK_FIRST_YEAR) * 12 + Number(since.slice(5, 7)) - 1
  const hash = createHash('sha256').update(`${no}:${id}:${ref}`).digest().readUInt16BE(0)
  const bits = (BigInt(no) << 26n) | (BigInt(month) << 16n) | BigInt(hash)
  const code = Array.from({ length: 8 }, (_, index) => CHECK_ALPHABET[Number((bits >> BigInt(35 - 5 * index)) & 31n)]).join('')
  return `VF-${code.slice(0, 4)}-${code.slice(4)}`
}

/** One person's entry, from their contributions in order of time. */
export function contributor(person: Person, contributions: Contribution[], no: number, firstRelease?: string): Contributor {
  const [first] = contributions
  const weights = Object.fromEntries(AREAS.map((area) => [area, 0])) as Record<Area, number>
  const repos = new Map<string, number>()
  const months = new Map<string, number>()
  const count = (kind: Kind): number => contributions.filter((contribution) => contribution.kind === kind).length
  for (const contribution of contributions) {
    const weight = WEIGHTS[contribution.kind]
    const month = contribution.date.slice(0, 7)
    weights[areaOf(contribution)] += weight
    repos.set(contribution.repo, (repos.get(contribution.repo) ?? 0) + 1)
    months.set(month, (months.get(month) ?? 0) + weight)
  }
  const id = idOf(person)
  const since = first.date.slice(0, 10)
  return {
    id,
    login: person.linked ? person.login : undefined,
    name: person.name,
    no,
    title: titleOf(weights),
    maintainer: contributions.some((contribution) => contribution.member),
    since,
    first: { kind: first.kind === 'coAuthored' ? 'commit' : first.kind, repo: first.repo, url: first.url, title: first.title },
    firstRelease,
    counts: {
      commits: count('commit'),
      coAuthored: count('coAuthored'),
      prs: count('pr'),
      merged: contributions.filter((contribution) => contribution.merged).length,
      reviews: count('review'),
      issues: count('issue'),
    },
    areas: shares(weights),
    repos: [...repos].sort(([a, countA], [b, countB]) => countB - countA || (a < b ? -1 : 1)),
    months: Object.fromEntries([...months].sort(([a], [b]) => (a < b ? -1 : 1))),
    check: checkCode(no, id, since, first.ref),
  }
}
