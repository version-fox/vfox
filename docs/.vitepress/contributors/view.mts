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

import { en } from './en.mts'
import type { ListEntry } from './text.mts'
import { TITLES } from './title.mts'
import type { Title } from './title.mts'
import { zh } from './zh.mts'

export const SORTS = ['number', 'newest', 'name'] as const
export type Sort = (typeof SORTS)[number]

/** What a visitor chose to see. An empty title is everyone. */
export interface View {
  query: string
  title: Title | ''
  sort: Sort
}

/** Without case and accents, so that "jerome" finds Jérôme. */
const plain = (text: string): string => text.normalize('NFKD').replace(/\p{M}/gu, '').toLowerCase()

function matches({ name, login, title, repos }: ListEntry, words: string[]): boolean {
  const text = plain([name, login ? `@${login}` : '', en[title], zh[title], ...repos].join('\n'))
  return words.every((word) => text.includes(word))
}

/** The people a view shows, in its order. */
export function arrange(entries: ListEntry[], { query, title, sort }: View, lang: string): ListEntry[] {
  const words = plain(query).split(/\s+/)
  const { compare } = new Intl.Collator(lang)
  const orders: Record<Sort, (a: ListEntry, b: ListEntry) => number> = {
    number: (a, b) => a.no - b.no,
    newest: (a, b) => b.since.localeCompare(a.since) || b.no - a.no,
    name: (a, b) => compare(a.name, b.name) || a.no - b.no,
  }
  return entries.filter((entry) => (!title || entry.title === title) && matches(entry, words)).sort(orders[sort])
}

const oneOf = <T extends string>(values: readonly T[], value: string | null): T | undefined => values.find((known) => known === value)

export function parseView(search: string): View {
  const parameters = new URLSearchParams(search)
  return {
    query: parameters.get('q') ?? '',
    title: oneOf(TITLES, parameters.get('title')) ?? '',
    sort: oneOf(SORTS, parameters.get('sort')) ?? 'number',
  }
}

/** The query of an address that shows a view, made from the one the address has now. */
export function toQuery(search: string, { query, title, sort }: View): string {
  const parameters = new URLSearchParams(search)
  for (const [key, value] of [['q', query.trim()], ['title', title], ['sort', sort === 'number' ? '' : sort]]) {
    if (value) parameters.set(key, value)
    else parameters.delete(key)
  }
  const text = parameters.toString()
  return text && `?${text}`
}
