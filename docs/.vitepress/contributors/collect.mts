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

import type { Graphql } from './github.mts'

/** The repository whose releases and docs the page looks at. */
export const CORE = 'vfox'

export interface Account {
  id: number
  login: string
  name: string | null
}

/** Who opened a pull request or an issue, or submitted a review. */
export interface Actor {
  /** GitHub's account type: User, Bot, Mannequin, Organization or EnterpriseUserAccount. */
  type: string
  login: string
  id?: number
  name?: string | null
}

export interface GitAuthor {
  name: string
  email: string
  user: Account | null
}

export interface Commit {
  repo: string
  oid: string
  date: string
  title: string
  url: string
  /** The author first, then the Co-authored-by co-authors. */
  authors: GitAuthor[]
}

export interface Review {
  author: Actor | null
  association: string
  date: string
  url: string
}

export interface Pull {
  repo: string
  number: number
  title: string
  url: string
  date: string
  merged: boolean
  author: Actor | null
  association: string
  /** The commit that merged it into the default branch. */
  mergeCommit: string | null
  reviews: Review[]
  /** Changed paths, collected for the core repository only. */
  files: string[]
}

export interface Issue {
  repo: string
  number: number
  title: string
  url: string
  date: string
  author: Actor | null
  association: string
}

export interface Release {
  tag: string
  oid: string
}

export interface Collected {
  /** The names of the repositories that were read. */
  repositories: string[]
  commits: Commit[]
  pulls: Pull[]
  issues: Issue[]
  /** Published releases of the core repository, oldest first. */
  releases: Release[]
}

interface Connection<N> {
  pageInfo: { hasNextPage: boolean; endCursor: string | null }
  nodes: N[]
}

type RawActor = { __typename: string; login: string; databaseId?: number; name?: string | null } | null
type RawAuthor = { name: string | null; email: string | null; user: { databaseId: number; login: string; name: string | null } | null }
type RawCommit = { oid: string; committedDate: string; messageHeadline: string; url: string; authors: { totalCount: number; nodes: RawAuthor[] } }
type RawReview = { url: string; state: string; submittedAt: string | null; authorAssociation: string; author: RawActor }
type RawPull = {
  id: string
  number: number
  title: string
  url: string
  createdAt: string
  merged: boolean
  author: RawActor
  authorAssociation: string
  mergeCommit: { oid: string } | null
  reviews: Connection<RawReview>
  files?: Connection<{ path: string }> | null
}
type RawIssue = { number: number; title: string; url: string; createdAt: string; author: RawActor; authorAssociation: string }
type RawRelease = { tagName: string; isDraft: boolean; tagCommit: { oid: string } | null }
type InRepository<F> = { repository: F | null }

const PAGE_INFO = 'pageInfo { hasNextPage endCursor }'
const ACTOR = '__typename login ... on User { databaseId name }'
const REVIEWS = `{ ${PAGE_INFO} nodes { url state submittedAt authorAssociation author { ${ACTOR} } } }`
const FILES = `{ ${PAGE_INFO} nodes { path } }`

const REPOSITORIES = `query Repositories($org: String!, $after: String) {
  organization(login: $org) {
    repositories(first: 100, after: $after, isFork: false, privacy: PUBLIC, orderBy: { field: NAME, direction: ASC }) {
      ${PAGE_INFO} nodes { name }
    }
  }
}`

const COMMITS = `query Commits($org: String!, $repo: String!, $after: String) {
  repository(owner: $org, name: $repo) {
    defaultBranchRef { target { ... on Commit { history(first: 100, after: $after) {
      ${PAGE_INFO} nodes {
        oid committedDate messageHeadline url
        authors(first: 100) { totalCount nodes { name email user { databaseId login name } } }
      }
    } } } }
  }
}`

const PULLS = `query PullRequests($org: String!, $repo: String!, $after: String, $files: Boolean!) {
  repository(owner: $org, name: $repo) {
    pullRequests(first: 100, after: $after, orderBy: { field: CREATED_AT, direction: ASC }) {
      ${PAGE_INFO} nodes {
        id number title url createdAt merged authorAssociation author { ${ACTOR} } mergeCommit { oid }
        reviews(first: 100) ${REVIEWS}
        files(first: 100) @include(if: $files) ${FILES}
      }
    }
  }
}`

const ISSUES = `query Issues($org: String!, $repo: String!, $after: String) {
  repository(owner: $org, name: $repo) {
    issues(first: 100, after: $after, orderBy: { field: CREATED_AT, direction: ASC }) {
      ${PAGE_INFO} nodes { number title url createdAt authorAssociation author { ${ACTOR} } }
    }
  }
}`

const RELEASES = `query Releases($org: String!, $repo: String!, $after: String) {
  repository(owner: $org, name: $repo) {
    releases(first: 100, after: $after, orderBy: { field: CREATED_AT, direction: ASC }) {
      ${PAGE_INFO} nodes { tagName isDraft tagCommit { oid } }
    }
  }
}`

const MORE_REVIEWS = `query MoreReviews($id: ID!, $after: String) {
  node(id: $id) { ... on PullRequest { more: reviews(first: 100, after: $after) ${REVIEWS} } }
}`

const MORE_FILES = `query MoreFiles($id: ID!, $after: String) {
  node(id: $id) { ... on PullRequest { more: files(first: 100, after: $after) ${FILES} } }
}`

/** Every node of a connection, one page per request, starting after a cursor. */
async function all<D, N>(
  graphql: Graphql,
  query: string,
  variables: Record<string, unknown>,
  connection: (data: D) => Connection<N>,
  after: string | null = null,
): Promise<N[]> {
  const nodes: N[] = []
  for (;;) {
    const page = connection(await graphql<D>(query, { ...variables, after }))
    nodes.push(...page.nodes)
    if (!page.pageInfo.hasNextPage) return nodes
    after = page.pageInfo.endCursor
  }
}

/**
 * What an answer holds under a key. GitHub answers null there, without an
 * error, for something it cannot read, and a history without it is not whole.
 */
function found<F>(value: F | null | undefined, what: string): F {
  if (value === null || value === undefined) throw new Error(`GitHub returned no ${what}`)
  return value
}

function inRepository<F>(data: InRepository<F>, org: string, repo: string): F {
  return found(data.repository, `repository ${org}/${repo}`)
}

/** The nodes of a nested connection, with the pages after its first one. */
async function complete<N>(graphql: Graphql, first: Connection<N>, more: string, id: string): Promise<N[]> {
  if (!first.pageInfo.hasNextPage) return first.nodes
  type Data = { node: { more: Connection<N> } | null }
  const rest = await all<Data, N>(graphql, more, { id }, (data) => found(data.node, `node ${id}`).more, first.pageInfo.endCursor)
  return [...first.nodes, ...rest]
}

const EMPTY = { pageInfo: { hasNextPage: false, endCursor: null }, nodes: [] }

const utc = (date: string): string => new Date(date).toISOString()

function actor(raw: RawActor): Actor | null {
  return raw && { type: raw.__typename, login: raw.login, id: raw.databaseId, name: raw.name }
}

async function commits(graphql: Graphql, org: string, repo: string): Promise<Commit[]> {
  type Data = InRepository<{ defaultBranchRef: { target: { history: Connection<RawCommit> } } | null }>
  // Only a repository without a default branch has no commits.
  const history = (data: Data) => inRepository(data, org, repo).defaultBranchRef?.target.history ?? EMPTY
  const raw = await all<Data, RawCommit>(graphql, COMMITS, { org, repo }, history)
  const cut = raw.find((commit) => commit.authors.totalCount > commit.authors.nodes.length)
  if (cut) throw new Error(`Commit ${cut.oid} of ${org}/${repo} has more authors than one request returns`)
  return raw.map((commit) => ({
    repo,
    oid: commit.oid,
    date: utc(commit.committedDate),
    title: commit.messageHeadline,
    url: commit.url,
    authors: commit.authors.nodes.map((author) => ({
      name: author.name ?? '',
      email: author.email ?? '',
      user: author.user && { id: author.user.databaseId, login: author.user.login, name: author.user.name },
    })),
  }))
}

async function pulls(graphql: Graphql, org: string, repo: string): Promise<Pull[]> {
  type Data = InRepository<{ pullRequests: Connection<RawPull> }>
  const variables = { org, repo, files: repo === CORE }
  const raw = await all<Data, RawPull>(graphql, PULLS, variables, (data) => inRepository(data, org, repo).pullRequests)
  const result: Pull[] = []
  for (const pull of raw) {
    const reviews = await complete(graphql, pull.reviews, MORE_REVIEWS, pull.id)
    const paths = pull.files ? await complete(graphql, pull.files, MORE_FILES, pull.id) : []
    result.push({
      repo,
      number: pull.number,
      title: pull.title,
      url: pull.url,
      date: utc(pull.createdAt),
      merged: pull.merged,
      author: actor(pull.author),
      association: pull.authorAssociation,
      mergeCommit: pull.mergeCommit?.oid ?? null,
      // A review that is still pending has no date and nobody else can see it.
      reviews: reviews.flatMap((review) =>
        review.submittedAt
          ? [{ author: actor(review.author), association: review.authorAssociation, date: utc(review.submittedAt), url: review.url }]
          : [],
      ),
      files: paths.map((file) => file.path),
    })
  }
  return result
}

async function issues(graphql: Graphql, org: string, repo: string): Promise<Issue[]> {
  type Data = InRepository<{ issues: Connection<RawIssue> }>
  const raw = await all<Data, RawIssue>(graphql, ISSUES, { org, repo }, (data) => inRepository(data, org, repo).issues)
  return raw.map((issue) => ({
    repo,
    number: issue.number,
    title: issue.title,
    url: issue.url,
    date: utc(issue.createdAt),
    author: actor(issue.author),
    association: issue.authorAssociation,
  }))
}

async function releases(graphql: Graphql, org: string): Promise<Release[]> {
  type Data = InRepository<{ releases: Connection<RawRelease> }>
  const raw = await all<Data, RawRelease>(graphql, RELEASES, { org, repo: CORE }, (data) => inRepository(data, org, CORE).releases)
  return raw.flatMap((release) => (release.isDraft || !release.tagCommit ? [] : [{ tag: release.tagName, oid: release.tagCommit.oid }]))
}

/** The commits, pull requests, reviews and issues of every public repository of an organization that is not a fork. */
export async function collect(graphql: Graphql, org: string): Promise<Collected> {
  type Data = { organization: { repositories: Connection<{ name: string }> } | null }
  const inOrganization = (data: Data) => found(data.organization, `organization ${org}`).repositories
  const listed = await all<Data, { name: string }>(graphql, REPOSITORIES, { org }, inOrganization)
  const repositories = listed.map((repository) => repository.name)
  const collected: Collected = { repositories, commits: [], pulls: [], issues: [], releases: [] }
  for (const repo of repositories) {
    collected.commits.push(...(await commits(graphql, org, repo)))
    collected.pulls.push(...(await pulls(graphql, org, repo)))
    collected.issues.push(...(await issues(graphql, org, repo)))
  }
  if (repositories.includes(CORE)) collected.releases = await releases(graphql, org)
  return collected
}
