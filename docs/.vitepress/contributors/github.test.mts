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
import { createGraphql } from './github.mts'

const answer = (body: unknown): Response => new Response(JSON.stringify(body))

function client(answers: Response[]) {
  const waits: number[] = []
  const graphql = createGraphql(
    'https://api.github.test/graphql',
    'token',
    async () => answers.shift()!,
    async (seconds) => void waits.push(seconds),
  )
  return { graphql, waits }
}

it('sends a request again after a server error and after a short Retry-After', async () => {
  const { graphql, waits } = client([
    new Response('', { status: 502 }),
    new Response('', { status: 403, headers: { 'retry-after': '7' } }),
    answer({ data: { organization: null } }),
  ])

  expect(await graphql('query', {})).toEqual({ organization: null })
  expect(waits).toEqual([1, 7])
})

it('gives up after the third failed attempt', async () => {
  const { graphql } = client([new Response('', { status: 502 }), new Response('', { status: 502 }), new Response('', { status: 502 })])

  await expect(graphql('query', {})).rejects.toThrow('GitHub GraphQL request failed: HTTP 502')
})

it.each([
  ['an error in the answer', answer({ data: null, errors: [{ message: 'API rate limit exceeded' }] }), 'API rate limit exceeded'],
  ['an error next to data', answer({ data: { organization: null }, errors: [{ message: 'Timeout on node' }] }), 'Timeout on node'],
  ['a refusal', new Response('', { status: 401 }), 'HTTP 401'],
  ['a long Retry-After', new Response('', { status: 403, headers: { 'retry-after': '3600' } }), 'HTTP 403'],
])('fails at once on %s', async (_, response, message) => {
  const { graphql, waits } = client([response])

  await expect(graphql('query', {})).rejects.toThrow(message)
  expect(waits).toEqual([])
})
