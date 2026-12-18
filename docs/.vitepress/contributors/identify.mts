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
import type { Actor, Collected, Commit, GitAuthor, Issue, Pull } from './collect.mts'
import { isDocsPath } from './history.mts'

export type Kind = 'commit' | 'coAuthored' | 'pr' | 'review' | 'issue'

export interface Person {
  /** What a card number is kept under: the GitHub account ID, or "~name" for commits without an account. */
  key: string
  /** As GitHub spells it. */
  login?: string
  /** The profile name, or the login, or the name on the commits. */
  name: string
  /** GitHub's Bot account type. */
  bot: boolean
  /** GitHub links the account in this history. One that is only known from a noreply address may be gone. */
  linked: boolean
}

export interface Contribution {
  person: Person
  kind: Kind
  repo: string
  date: string
  url: string
  title: string
  /** The commit hash, or "repo#number" for a pull request, a review or an issue. */
  ref: string
  merged: boolean
  /** Changes nothing but the docs of the core repository. */
  docs: boolean
  /** Made as an owner or a member of the organization. */
  member: boolean
}

interface Identity {
  name: string
  email: string
}

const NOREPLY = /^(\d+)\+(.+)@users\.noreply\.github\.com$/i
const MEMBER_ASSOCIATIONS = ['OWNER', 'MEMBER']

/** The login in lower case, or "~name". */
export const idOf = (person: Person): string => person.login?.toLowerCase() ?? person.key

/** A name as it is shown: profile names come with control characters and stray spaces. */
const clean = (name: string): string => name.normalize('NFC').replace(/[\p{Cc}\s]+/gu, ' ').trim()

/** A name for comparing: "tao wong" and "TaoWong" are the same. */
const fold = (name: string): string => name.replace(/\s+/g, '').toLowerCase()

const mailmapKey = (email: string, name: string): string => `${email.toLowerCase()}\n${name.toLowerCase()}`

/** Reads a .mailmap in git's format and returns the lookup from a commit identity to the proper one. */
export function parseMailmap(text: string): (identity: Identity) => Identity {
  const entries = new Map<string, Partial<Identity>>()
  for (const line of text.split('\n')) {
    const match = /^([^<#]*)<([^>]*)>(?:([^<#]*)<([^>]*)>)?\s*(?:#.*)?$/.exec(line)
    if (!match) continue
    const [, properName, first, commitName, second] = match
    entries.set(mailmapKey(second ?? first, commitName?.trim() ?? ''), {
      name: properName.trim() || undefined,
      email: second === undefined ? undefined : first,
    })
  }
  return (identity) => {
    const proper = entries.get(mailmapKey(identity.email, identity.name)) ?? entries.get(mailmapKey(identity.email, ''))
    return { name: proper?.name ?? identity.name, email: proper?.email ?? identity.email }
  }
}

const byDateThenRef = (a: { date: string; ref: string }, b: { date: string; ref: string }): number =>
  a.date < b.date ? -1 : a.date > b.date ? 1 : a.ref < b.ref ? -1 : a.ref > b.ref ? 1 : 0

/**
 * Who a record belongs to. A person is a GitHub account where there is one:
 * the account the record is linked to, then the account of an ID+login noreply
 * address, also after .mailmap, then an account on the same commit that has
 * the commit's name as its login or profile name. What is left is a person by
 * name.
 */
function people(collected: Collected, mailmap: string) {
  const accounts = new Map<string, Person>()
  const proper = parseMailmap(mailmap)

  function account(id: number, login: string, name: string | null | undefined, linked: boolean): Person {
    const key = String(id)
    const person = accounts.get(key) ?? { key, login, name: clean(name ?? '') || login, bot: false, linked }
    accounts.set(key, person)
    return person
  }

  // The accounts GitHub links are registered first, so that a noreply address
  // that names one of them finds its current login and profile name.
  for (const { user } of collected.commits.flatMap((commit) => commit.authors)) {
    if (user) account(user.id, user.login, user.name, true)
  }
  const actors = [
    ...collected.pulls.flatMap((pull) => [pull.author, ...pull.reviews.map((review) => review.author)]),
    ...collected.issues.map((issue) => issue.author),
  ]
  for (const actor of actors) {
    if (actor?.type === 'User' && actor.id !== undefined) account(actor.id, actor.login, actor.name, true)
  }

  return {
    ofActor(actor: Actor | null): Person | null {
      if (actor?.type === 'Bot') return { key: `bot:${actor.login}`, login: actor.login, name: actor.login, bot: true, linked: true }
      return (actor?.type === 'User' && accounts.get(String(actor.id))) || null
    },
    /**
     * The person behind an author or co-author line of a commit. `near` are the
     * accounts on the same commit: a squash merge often names its author a
     * second time, by the name and address of their own machine.
     */
    ofAuthor(author: GitAuthor, near: (Person | null)[]): Person | null {
      if (author.user) return account(author.user.id, author.user.login, author.user.name, true)
      const mapped = proper(author)
      const noreply = NOREPLY.exec(author.email) ?? NOREPLY.exec(mapped.email)
      if (noreply) return account(Number(noreply[1]), noreply[2], null, false)
      const name = clean(mapped.name)
      if (!name) return null
      const same = near.filter((person) => [person?.login, person?.name].some((known) => known && fold(known) === fold(name)))
      const [match, ...others] = new Set(same)
      return match && others.length === 0 ? match : { key: `~${name}`, name, bot: false, linked: false }
    },
  }
}

type People = ReturnType<typeof people>

const made = (person: Person | null, kind: Kind, record: Omit<Contribution, 'person' | 'kind'>): Contribution[] =>
  person ? [{ person, kind, ...record }] : []

/** The contributions of a commit. `merged` is the author of the pull request that the commit merged. */
function ofCommit(commit: Commit, who: People, docsCommits: ReadonlySet<string>, merged: Person | null): Contribution[] {
  const record = {
    repo: commit.repo,
    date: commit.date,
    url: commit.url,
    title: commit.title,
    ref: commit.oid,
    merged: false,
    docs: commit.repo === CORE && docsCommits.has(commit.oid),
    member: false,
  }
  const [first, ...rest] = commit.authors
  const author = first ? who.ofAuthor(first, [merged]) : null
  // Someone named twice on a commit, or as their own co-author, is credited once.
  const named = rest.map((line) => who.ofAuthor(line, [author, merged]))
  const coAuthors = new Map(named.flatMap((person) => (person ? [[person.key, person]] : [])))
  if (author) coAuthors.delete(author.key)
  return [...made(author, 'commit', record), ...[...coAuthors.values()].flatMap((coAuthor) => made(coAuthor, 'coAuthored', record))]
}

function ofPull(pull: Pull, who: People): Contribution[] {
  const record = { repo: pull.repo, title: pull.title, ref: `${pull.repo}#${pull.number}`, merged: false, docs: false }
  const author = who.ofActor(pull.author)
  const reviews = pull.reviews.flatMap((review) => {
    const reviewer = who.ofActor(review.author)
    if (reviewer?.key === author?.key) return []
    const member = MEMBER_ASSOCIATIONS.includes(review.association)
    return made(reviewer, 'review', { ...record, date: review.date, url: review.url, member })
  })
  const opened = made(author, 'pr', {
    ...record,
    date: pull.date,
    url: pull.url,
    merged: pull.merged,
    docs: pull.repo === CORE && pull.files.length > 0 && pull.files.every(isDocsPath),
    member: MEMBER_ASSOCIATIONS.includes(pull.association),
  })
  return [...opened, ...reviews]
}

function ofIssue(issue: Issue, who: People): Contribution[] {
  return made(who.ofActor(issue.author), 'issue', {
    repo: issue.repo,
    date: issue.date,
    url: issue.url,
    title: issue.title,
    ref: `${issue.repo}#${issue.number}`,
    merged: false,
    docs: false,
    member: MEMBER_ASSOCIATIONS.includes(issue.association),
  })
}

/** Turns the collected records into contributions, each with the person it belongs to, in order of time. */
export function identify(collected: Collected, mailmap: string, docsCommits: ReadonlySet<string>): Contribution[] {
  // In order of time, so that an account that is only known from noreply
  // addresses has the login of its first commit, however the records arrive.
  const commits = [...collected.commits].sort((a, b) => byDateThenRef({ date: a.date, ref: a.oid }, { date: b.date, ref: b.oid }))
  const who = people(collected, mailmap)
  const mergedBy = new Map(collected.pulls.map((pull) => [pull.mergeCommit, who.ofActor(pull.author)]))
  return [
    ...commits.flatMap((commit) => ofCommit(commit, who, docsCommits, mergedBy.get(commit.oid) ?? null)),
    ...collected.pulls.flatMap((pull) => ofPull(pull, who)),
    ...collected.issues.flatMap((issue) => ofIssue(issue, who)),
  ].sort(byDateThenRef)
}
