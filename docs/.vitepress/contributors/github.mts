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

export type Graphql = <T>(query: string, variables: Record<string, unknown>) => Promise<T>

const ATTEMPTS = 3
const LONGEST_WAIT_SECONDS = 60

type Answer<T> = { data: T } | { error: string; wait?: number }

/**
 * A GraphQL client for the GitHub API. A request that GitHub asks to repeat
 * (a server error, or a secondary rate limit with a short Retry-After) is sent
 * again; anything else fails, so that an incomplete history is never published.
 */
export function createGraphql(
  url: string,
  token: string,
  fetchFn: typeof fetch = fetch,
  sleep: (seconds: number) => Promise<void> = (seconds) => new Promise((resolve) => setTimeout(resolve, seconds * 1000)),
): Graphql {
  async function send<T>(body: string, attempt: number): Promise<Answer<T>> {
    let response: Response
    try {
      response = await fetchFn(url, {
        method: 'POST',
        headers: { authorization: `bearer ${token}`, 'content-type': 'application/json' },
        body,
      })
    } catch (cause) {
      return { error: String(cause), wait: attempt }
    }
    if (response.ok) {
      const answer = (await response.json()) as { data?: T; errors?: { message: string }[] }
      if (answer.errors?.length || !answer.data) {
        return { error: answer.errors?.map((error) => error.message).join('; ') || 'no data in the answer' }
      }
      return { data: answer.data }
    }
    const retryAfter = Number(response.headers.get('retry-after'))
    const error = `HTTP ${response.status}`
    if (retryAfter > 0) return retryAfter <= LONGEST_WAIT_SECONDS ? { error, wait: retryAfter } : { error }
    return response.status >= 500 ? { error, wait: attempt } : { error }
  }

  return async function graphql<T>(query: string, variables: Record<string, unknown>): Promise<T> {
    const body = JSON.stringify({ query, variables })
    for (let attempt = 1; ; attempt++) {
      const answer = await send<T>(body, attempt)
      if ('data' in answer) return answer.data
      if (answer.wait === undefined || attempt === ATTEMPTS) {
        throw new Error(`GitHub GraphQL request failed: ${answer.error}`)
      }
      await sleep(answer.wait)
    }
  }
}
