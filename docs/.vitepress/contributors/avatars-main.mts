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

// Downloads the avatars of the contributors page into the site, as WebP. Run it
// after docs:contributors, which writes the two files it reads. It needs no
// token: npm run docs:avatars

import { mkdirSync, readFileSync, rmSync, writeFileSync } from 'node:fs'
import { join } from 'node:path'
import { avatarSources, collectAvatars, downloadAvatar } from './avatars.mts'
import { parsePublished } from './number.mts'

const data = join(import.meta.dirname, '../../public/contributors')
const output = join(data, 'avatars')

const read = (file: string): string => readFileSync(join(data, file), 'utf8')
const sources = avatarSources(JSON.parse(read('contributors.json')), parsePublished(read('numbers.json')))

rmSync(output, { recursive: true, force: true })
mkdirSync(output)
const missing = await collectAvatars(sources, {
  load: (account) => downloadAvatar(account),
  write: (no, webp) => writeFileSync(join(output, `${no}.webp`), webp),
  warn: console.warn,
})
console.log(`${sources.length - missing} avatars, ${missing} missing`)
