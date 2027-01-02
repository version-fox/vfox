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

import sharp from 'sharp'
import type { Contributor } from './model.mts'
import type { Numbers } from './number.mts'

export interface AvatarSource {
  no: number
  account: string
}

export interface AvatarSteps {
  load: (account: string) => Promise<Uint8Array>
  write: (no: number, webp: Buffer) => void
  warn: (message: string) => void
}

const HOST = 'https://avatars.githubusercontent.com'
const SIZE = 160
const QUALITY = 80

const ATTEMPTS = 3
const TIMEOUT_MS = 10_000
const MAX_BYTES = 1024 ** 2
const PICTURE_TYPES = ['image/jpeg', 'image/png', 'image/gif', 'image/webp']

const MAX_PIXELS = 2048 ** 2
const DECODE_SECONDS = 10

const AT_ONCE = 8
/** One in this many avatars may be missing. More than that is an outage. */
const ONE_IN = 20

// An avatar is a file from a stranger: only these four decoders may read it.
sharp.block({ operation: ['VipsForeignLoad'] })
sharp.unblock({
  operation: ['VipsForeignLoadJpegBuffer', 'VipsForeignLoadPngBuffer', 'VipsForeignLoadNsgifBuffer', 'VipsForeignLoadWebpBuffer'],
})

/** Who has an avatar to download. The account ID is only in numbers.json. */
export function avatarSources(contributors: Pick<Contributor, 'no' | 'login'>[], numbers: Numbers): AvatarSource[] {
  const accounts = new Map([...numbers].map(([key, no]) => [no, key]))
  return contributors
    .filter(({ login }) => login)
    .map(({ no }) => {
      const account = accounts.get(no) ?? ''
      if (!/^\d+$/.test(account)) throw new Error(`numbers.json: No. ${no} has no account, but contributors.json has a login`)
      return { no, account }
    })
}

async function read(response: Response): Promise<Buffer> {
  const chunks: Uint8Array[] = []
  let size = 0
  for await (const chunk of response.body ?? []) {
    size += chunk.length
    if (size > MAX_BYTES) throw new Error(`larger than ${MAX_BYTES} bytes`)
    chunks.push(chunk)
  }
  return Buffer.concat(chunks)
}

/** Downloads an avatar. The request has no credentials, and any redirect is a failure. */
export async function downloadAvatar(
  account: string,
  fetchFn: typeof fetch = fetch,
  sleep: (seconds: number) => Promise<void> = (seconds) => new Promise((resolve) => setTimeout(resolve, seconds * 1000)),
): Promise<Buffer> {
  for (let attempt = 1; ; attempt++) {
    let again = true
    try {
      const response = await fetchFn(`${HOST}/u/${account}?s=${SIZE}`, { redirect: 'error', signal: AbortSignal.timeout(TIMEOUT_MS) })
      again = response.status === 429 || response.status >= 500
      if (!response.ok) throw new Error(`HTTP ${response.status}`)
      const type = response.headers.get('content-type')
      if (!PICTURE_TYPES.includes(type ?? '')) throw new Error(`not a picture: ${type}`)
      again = true
      return await read(response)
    } catch (cause) {
      if (!again || attempt === ATTEMPTS) throw cause
    }
    await sleep(attempt)
  }
}

export function toWebp(picture: Uint8Array): Promise<Buffer> {
  return sharp(picture, { limitInputPixels: MAX_PIXELS, failOn: 'error' })
    .timeout({ seconds: DECODE_SECONDS })
    .resize(SIZE, SIZE)
    .webp({ quality: QUALITY })
    .toBuffer()
}

/** Writes the avatar of everyone and returns how many are missing. Throws when so many are that the site should not be published. */
export async function collectAvatars(sources: AvatarSource[], { load, write, warn }: AvatarSteps): Promise<number> {
  const allowed = Math.max(1, Math.floor(sources.length / ONE_IN))
  const queue = [...sources]
  let missing = 0
  const worker = async (): Promise<void> => {
    for (let source = queue.shift(); source; source = queue.shift()) {
      try {
        write(source.no, await toWebp(await load(source.account)))
      } catch (cause) {
        const reason = cause instanceof Error ? cause.message : String(cause)
        missing += 1
        warn(`No. ${source.no}: no avatar, the card shows the initial (${reason})`)
        if (missing > allowed) throw new Error(`More than ${allowed} of ${sources.length} avatars failed, the last one with ${reason}`)
      }
    }
  }
  await Promise.all(Array.from({ length: AT_ONCE }, worker))
  return missing
}
