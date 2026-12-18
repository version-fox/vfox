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

/** Card numbers by person: the GitHub account ID, or "~name", to the number. */
export type Numbers = Map<string, number>

type Fetch = (url: string) => Promise<{ status: number; ok: boolean; text(): Promise<string> }>

const NUMBERS_PATH = '/contributors/numbers.json'
const PAGE_PATH = '/contributors/'

interface Entry {
  key: string | undefined
  no: number
  /** Where the entry was read, for the error message. */
  where: string
}

function toNumbers(entries: Entry[]): Numbers {
  const numbers: Numbers = new Map()
  const taken = new Set<number>()
  for (const { key, no, where } of entries) {
    if (key === undefined) throw new Error(`${where}: expected an account ID or a name`)
    if (!Number.isSafeInteger(no) || no < 1) throw new Error(`${where}: ${no} is not a card number`)
    if (taken.has(no)) throw new Error(`${where}: number ${no} is given twice`)
    if (numbers.has(key)) throw new Error(`${where}: ${key} has two numbers`)
    taken.add(no)
    numbers.set(key, no)
  }
  return numbers
}

/** Reads numbers.txt: "number login account-ID" or "number ~name" per line, and # starts a comment line. */
export function parseSeed(text: string): Numbers {
  const lines = text.split(/\r?\n/).map((line, index) => ({ line, where: `numbers.txt line ${index + 1}` }))
  return toNumbers(
    lines
      .filter(({ line }) => line.trim() && !line.startsWith('#'))
      .map(({ line, where }) => {
        const match = /^(\d+) (?:(~.+)|\S+ (\d+))$/.exec(line)
        if (!match) throw new Error(`${where}: expected "number login account-ID" or "number ~name"`)
        return { key: match[2] ?? match[3], no: Number(match[1]), where }
      }),
  )
}

/** The key of a numbers.json entry, which has an account ID or a name, never both. */
function keyOf(entry: { account?: unknown; name?: unknown } | null): string | undefined {
  const { account, name } = entry ?? {}
  if (name === undefined && Number.isSafeInteger(account)) return String(account)
  if (account === undefined && typeof name === 'string' && name) return `~${name}`
  return undefined
}

export function parsePublished(json: string): Numbers {
  const entries: unknown = JSON.parse(json)
  if (!Array.isArray(entries)) throw new Error('numbers.json: expected a list')
  return toNumbers(entries.map((entry) => ({ key: keyOf(entry), no: entry?.no, where: `numbers.json entry ${JSON.stringify(entry)}` })))
}

export function serialize(numbers: Numbers): string {
  const entries = [...numbers]
    .sort(([, a], [, b]) => a - b)
    .map(([key, no]) => (key.startsWith('~') ? { no, name: key.slice(1) } : { no, account: Number(key) }))
  return `${JSON.stringify(entries)}\n`
}

/**
 * The numbers the site has published, or null when it has never published any:
 * the file and the contributors page are both missing from a site that answers.
 * A file that is missing later, cannot be fetched or cannot be read is an
 * error, because a build without it would number people again.
 */
export async function readPublished(fetchFn: Fetch, site: string): Promise<Numbers | null> {
  const get = async (path: string) => {
    const response = await fetchFn(site + path).catch((cause) => {
      throw new Error(`Cannot read ${site}${path}: ${cause}`)
    })
    if (!response.ok && response.status !== 404) throw new Error(`${site}${path} answered HTTP ${response.status}`)
    return response
  }
  const file = await get(NUMBERS_PATH)
  if (file.ok) {
    try {
      return parsePublished(await file.text())
    } catch (cause) {
      throw new Error(`${site}${NUMBERS_PATH} is not the file a build writes: ${cause}`)
    }
  }
  if ((await get(PAGE_PATH)).ok) throw new Error(`${site}${NUMBERS_PATH} is missing, but ${site}${PAGE_PATH} is deployed`)
  if (!(await get('/')).ok) {
    throw new Error(`${site}${NUMBERS_PATH} is missing and so is ${site}/, so this is not taken for the first deployment`)
  }
  return null
}

/**
 * The numbers a build starts from: the published ones, or on the first
 * deployment the reviewed list in git. The published numbers have to agree
 * with that list, since a published number never changes.
 */
export function startingNumbers(seed: Numbers, published: Numbers | null): Numbers {
  if (!published) return seed
  for (const [key, no] of seed) {
    if (published.get(key) !== no) throw new Error(`numbers.json does not give ${key} the number ${no} that numbers.txt has`)
  }
  return published
}

/** Appends the people who have no number yet, in the order given. No number is ever given twice. */
export function assign(known: Numbers, people: string[]): Numbers {
  const numbers: Numbers = new Map(known)
  let last = Math.max(0, ...known.values())
  for (const key of people) {
    if (!numbers.has(key)) numbers.set(key, ++last)
  }
  return numbers
}
