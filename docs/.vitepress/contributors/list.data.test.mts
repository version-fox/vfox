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

import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import loader from './list.data.mts'
import { checkTexts } from './text.mts'

vi.mock('./text.mts', { spy: true })

let folder: string
beforeEach(() => {
  folder = mkdtempSync(join(tmpdir(), 'list-'))
})
afterEach(() => rmSync(folder, { recursive: true }))

const PERSON = { id: 'x', title: 'scout', maintainer: false, since: '2024-01-01', repos: [['vfox', 3], ['vfox-java', 1]], check: 'VF-0000-0000' }

it('gives the page what a card shows, and says who has an avatar', async () => {
  const file = join(folder, 'contributors.json')
  writeFileSync(file, JSON.stringify([{ ...PERSON, no: 1, name: 'Han Li', login: 'aooohan', maintainer: true }, { ...PERSON, no: 2, name: 'Zed' }]))
  mkdirSync(join(folder, 'avatars'))
  writeFileSync(join(folder, 'avatars', '1.webp'), '')

  const { entries } = await loader.load([file])

  const card = { title: 'scout', since: '2024-01-01', repos: ['vfox', 'vfox-java'], check: 'VF-0000-0000' }
  expect(entries).toEqual([
    { ...card, no: 1, name: 'Han Li', login: 'aooohan', maintainer: true, avatar: true },
    { ...card, no: 2, name: 'Zed' },
  ])
})

it('has nobody when the data was not collected, and checks the texts in every build', async () => {
  expect((await loader.load([])).entries).toEqual([])
  expect(checkTexts).toHaveBeenCalled()
})
