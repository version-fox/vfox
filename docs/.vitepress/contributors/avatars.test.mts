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
import { describe, expect, it, vi } from 'vitest'
import { avatarSources, collectAvatars, downloadAvatar, toWebp } from './avatars.mts'

const picture = (width: number, height: number) =>
  sharp({ create: { width, height, channels: 3, background: '#fea222' } })

const PNG = await picture(420, 420).png().toBuffer()

const answer = (body: BodyInit | null, init: ResponseInit = {}) =>
  new Response(body, { headers: { 'content-type': 'image/png' }, ...init })

const noWait = async () => {}

describe('avatarSources', () => {
  it('takes the account ID from numbers.json and leaves out people without a linked account', () => {
    const contributors = [
      { no: 1, login: 'aooohan' },
      { no: 2, login: undefined },
      { no: 40, login: undefined },
    ]
    const numbers = new Map([['40265686', 1], ['77', 2], ['~taowong', 40]])

    expect(avatarSources(contributors, numbers)).toEqual([{ no: 1, account: '40265686' }])
  })

  it.each(['~someone', '77/../../x', 'x77'])('stops when the number of a person with a login belongs to %s, which is no account ID', (key) => {
    expect(() => avatarSources([{ no: 3, login: 'someone' }], new Map([[key, 3]]))).toThrow('No. 3 has no account')
  })
})

describe('downloadAvatar', () => {
  it('asks the avatar host by account ID, without credentials and without following a redirect', async () => {
    const fetchFn = vi.fn(async () => answer(PNG))

    await downloadAvatar('40265686', fetchFn, noWait)

    const [url, init] = fetchFn.mock.calls[0] as unknown as [string, RequestInit]
    expect(url).toBe('https://avatars.githubusercontent.com/u/40265686?s=160')
    expect(init.redirect).toBe('error')
    expect(init.signal).toBeInstanceOf(AbortSignal)
    expect(init.headers).toBeUndefined()
  })

  it('waits and tries again after a failure on the way or when there are too many requests', async () => {
    const sleep = vi.fn(noWait)
    const fetchFn = vi
      .fn()
      .mockRejectedValueOnce(new TypeError('fetch failed'))
      .mockResolvedValueOnce(answer(null, { status: 429 }))
      .mockResolvedValueOnce(answer(PNG))

    expect(await downloadAvatar('1', fetchFn, sleep)).toEqual(PNG)
    expect(sleep.mock.calls).toEqual([[1], [2]])
  })

  it('tries again when an answer breaks off', async () => {
    const half = new ReadableStream({ start: (controller) => controller.error(new TypeError('terminated')) })
    const fetchFn = vi.fn().mockResolvedValueOnce(answer(half)).mockResolvedValueOnce(answer(PNG))

    expect(await downloadAvatar('1', fetchFn, noWait)).toEqual(PNG)
  })

  it('gives up after three attempts, and at once when asking again cannot help', async () => {
    const down = vi.fn(async () => answer(null, { status: 502 }))
    await expect(downloadAvatar('1', down, noWait)).rejects.toThrow('HTTP 502')
    expect(down).toHaveBeenCalledTimes(3)

    const gone = vi.fn(async () => answer(null, { status: 404 }))
    await expect(downloadAvatar('1', gone, noWait)).rejects.toThrow('HTTP 404')
    expect(gone).toHaveBeenCalledTimes(1)
  })

  it.each(['text/html', 'image/svg+xml', ''])('refuses an answer of type "%s"', async (type) => {
    const fetchFn = async () => answer('<svg/>', { headers: { 'content-type': type } })

    await expect(downloadAvatar('1', fetchFn, noWait)).rejects.toThrow('not a picture')
  })

  it('stops reading an answer that is too large, whatever length it announces', async () => {
    let sent = 0
    const endless = () =>
      new ReadableStream({
        pull(controller) {
          sent += 1
          controller.enqueue(new Uint8Array(256 * 1024))
        },
      })
    const fetchFn = async () => answer(endless(), { headers: { 'content-type': 'image/png', 'content-length': '10' } })

    await expect(downloadAvatar('1', fetchFn, noWait)).rejects.toThrow('larger than')
    expect(sent).toBeLessThan(30)
  })
})

describe('toWebp', () => {
  it.each(['jpeg', 'png', 'gif', 'webp'] as const)('reads %s', async (format) => {
    const webp = await toWebp(await picture(200, 200).toFormat(format).toBuffer())

    expect((await sharp(webp).metadata()).format).toBe('webp')
  })

  it.each([
    ['larger', 420, 420],
    ['smaller', 40, 40],
    ['wider', 300, 100],
  ])('makes a %s picture a 160px square', async (_, width, height) => {
    const { format, width: w, height: h } = await sharp(await toWebp(await picture(width, height).jpeg().toBuffer())).metadata()

    expect({ format, w, h }).toEqual({ format: 'webp', w: 160, h: 160 })
  })

  it('drops the metadata, which can hold a place', async () => {
    const photo = await picture(200, 200).withExif({ IFD3: { GPSLatitudeRef: 'N', GPSLatitude: '51/1 30/1 0/1' } }).jpeg().toBuffer()
    expect((await sharp(photo).metadata()).exif).toBeDefined()

    expect((await sharp(await toWebp(photo)).metadata()).exif).toBeUndefined()
  })

  it.each([
    ['an SVG', async () => Buffer.from('<svg xmlns="http://www.w3.org/2000/svg" width="9" height="9"/>')],
    ['a TIFF', async () => picture(9, 9).tiff().toBuffer()],
    ['a page that says it is a picture', async () => Buffer.from('<!doctype html>')],
    ['half a picture', async () => PNG.subarray(0, PNG.length / 2)],
    ['a picture with too many pixels', async () => picture(5000, 5000).png().toBuffer()],
  ])('refuses %s', async (_, input) => {
    await expect(toWebp(await input())).rejects.toThrow()
  })
})

describe('collectAvatars', () => {
  const people = (count: number) => Array.from({ length: count }, (_, index) => ({ no: index + 1, account: String(index + 1) }))

  it('writes one picture per person and reports the ones that failed', async () => {
    const written = new Map<number, Buffer>()
    const warnings: string[] = []

    const missing = await collectAvatars(people(40), {
      load: async (account) => {
        if (account === '7') throw new Error('HTTP 404')
        return PNG
      },
      write: (no, webp) => void written.set(no, webp),
      warn: (message) => void warnings.push(message),
    })

    expect(missing).toBe(1)
    expect(written.size).toBe(39)
    expect(written.has(7)).toBe(false)
    expect((await sharp(written.get(1)).metadata()).format).toBe('webp')
    expect(warnings).toEqual(['No. 7: no avatar, the card shows the initial (HTTP 404)'])
  })

  it('allows two missing avatars out of forty but stops at three', async () => {
    const collect = (failures: number) => collectAvatars(people(40), {
      load: async (account) => {
        if (Number(account) <= failures) throw new Error('HTTP 503')
        return PNG
      },
      write: () => {},
      warn: () => {},
    })

    expect(await collect(2)).toBe(2)
    await expect(collect(3)).rejects.toThrow('More than 2 of 40 avatars failed')
  })

  it('stops the build early when more than one in twenty fails', async () => {
    const load = vi.fn(async () => {
      throw new Error('HTTP 503')
    })

    await expect(collectAvatars(people(400), { load, write: () => {}, warn: () => {} })).rejects.toThrow(
      'More than 20 of 400 avatars failed, the last one with HTTP 503',
    )
    expect(load.mock.calls.length).toBeLessThan(40)
  })

  it('lets one failure pass when there are only a few people, and has nothing to do for nobody', async () => {
    const failing = { load: () => Promise.reject(new Error('HTTP 503')), write: () => {}, warn: () => {} }

    expect(await collectAvatars(people(1), failing)).toBe(1)
    expect(await collectAvatars([], failing)).toBe(0)
  })

  it('asks for at most eight at a time', async () => {
    let open = 0
    let most = 0
    await collectAvatars(people(30), {
      load: async () => {
        most = Math.max(most, ++open)
        await new Promise((resolve) => setTimeout(resolve, 1))
        open--
        return PNG
      },
      write: () => {},
      warn: () => {},
    })

    expect(most).toBe(8)
  })
})
