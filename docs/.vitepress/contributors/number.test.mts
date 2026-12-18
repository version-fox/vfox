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
import { assign, parsePublished, parseSeed, readPublished, serialize, startingNumbers } from './number.mts'

const SITE = 'https://vfox.test'
const PUBLISHED = '[{"no":1,"account":1001},{"no":2,"name":"Ada Lovelace"}]\n'

/** A site that answers each path with a status, and with numbers.json where it has one. */
const site = (statuses: Record<string, number>, numbers = PUBLISHED) => async (url: string) => {
  const status = statuses[url.slice(SITE.length)]
  return { status, ok: status === 200, text: async () => numbers }
}

it('reads the reviewed list of numbers', () => {
  const seed = parseSeed('# The first numbers.\n\n1 mona 1001\r\n2 ~Ada Lovelace\n')

  expect([...seed]).toEqual([
    ['1001', 1],
    ['~Ada Lovelace', 2],
  ])
})

it.each([
  ['1 mona', 'numbers.txt line 1: expected "number login account-ID" or "number ~name"'],
  ['1 mona 1001\n1 octo-dev 1003', 'numbers.txt line 2: number 1 is given twice'],
  ['1 mona 1001\n2 mona-lisa 1001', 'numbers.txt line 2: 1001 has two numbers'],
  ['0 mona 1001', 'numbers.txt line 1: 0 is not a card number'],
])('refuses the list %j', (text, message) => {
  expect(() => parseSeed(text)).toThrow(message)
})

it('writes the published numbers in order, and reads them back', () => {
  const numbers = new Map([
    ['~Ada Lovelace', 2],
    ['1001', 1],
  ])

  expect(serialize(numbers)).toBe(PUBLISHED)
  expect(parsePublished(PUBLISHED)).toEqual(new Map([...numbers].reverse()))
})

it.each([
  ['{"1001":1}', 'expected a list'],
  ['[{"no":1,"account":1001},{"no":1,"account":1003}]', 'number 1 is given twice'],
  ['[{"no":1,"account":1001},{"no":2,"account":1001}]', '1001 has two numbers'],
  ['[{"no":1,"account":1001,"name":"Mona"}]', 'expected an account ID or a name'],
  ['[{"no":"1","account":1001}]', '1 is not a card number'],
  ['[{"no":1,"account":1001}', 'JSON'],
])('refuses the published numbers %j', (json, message) => {
  expect(() => parsePublished(json)).toThrow(message)
})

it('uses the numbers the site has published', async () => {
  const published = await readPublished(site({ '/contributors/numbers.json': 200 }), SITE)

  expect(published).toEqual(parsePublished(PUBLISHED))
})

it('accepts a missing file only when the contributors page has never been deployed', async () => {
  const first = site({ '/contributors/numbers.json': 404, '/contributors/': 404, '/': 200 })

  expect(await readPublished(first, SITE)).toBeNull()
})

it.each([
  [
    'the page is deployed but the file is missing',
    { '/contributors/numbers.json': 404, '/contributors/': 200, '/': 200 },
    'https://vfox.test/contributors/numbers.json is missing, but https://vfox.test/contributors/ is deployed',
  ],
  [
    'the page cannot be read',
    { '/contributors/numbers.json': 404, '/contributors/': 503, '/': 200 },
    'https://vfox.test/contributors/ answered HTTP 503',
  ],
  [
    'the whole site is missing',
    { '/contributors/numbers.json': 404, '/contributors/': 404, '/': 404 },
    'https://vfox.test/contributors/numbers.json is missing and so is https://vfox.test/',
  ],
  [
    'the file cannot be read',
    { '/contributors/numbers.json': 503, '/contributors/': 404, '/': 200 },
    'https://vfox.test/contributors/numbers.json answered HTTP 503',
  ],
])('stops the build when %s', async (_, statuses, message) => {
  await expect(readPublished(site(statuses), SITE)).rejects.toThrow(message)
})

it('stops the build when the file is not what a build writes, and names it', async () => {
  const page = site({ '/contributors/numbers.json': 200 }, '<!DOCTYPE html>')

  await expect(readPublished(page, SITE)).rejects.toThrow(
    'https://vfox.test/contributors/numbers.json is not the file a build writes: SyntaxError',
  )
})

it('starts from the reviewed list on the first deployment, and from the published numbers after it', () => {
  const seed = parseSeed('1 mona 1001\n')
  const published = parsePublished(PUBLISHED)

  expect(startingNumbers(seed, null)).toBe(seed)
  expect(startingNumbers(seed, published)).toBe(published)
})

it.each([
  ['differs from', '1 mona 1001\n3 ~Ada Lovelace\n', 'numbers.json does not give ~Ada Lovelace the number 3 that numbers.txt has'],
  ['lacks an entry of', '1 mona 1001\n3 octo-dev 1003\n', 'numbers.json does not give 1003 the number 3 that numbers.txt has'],
])('stops the build when the published file %s the reviewed list', (_, seed, message) => {
  expect(() => startingNumbers(parseSeed(seed), parsePublished(PUBLISHED))).toThrow(message)
})

it('appends newcomers after the highest number ever given', () => {
  const known = new Map([
    ['1001', 1],
    ['1003', 5],
  ])

  expect([...assign(known, ['1002', '1003', '~Ada Lovelace', '1001'])]).toEqual([
    ['1001', 1],
    ['1003', 5],
    ['1002', 6],
    ['~Ada Lovelace', 7],
  ])
})
