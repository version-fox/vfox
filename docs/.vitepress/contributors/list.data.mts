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

import { existsSync, readFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import { defineLoader } from 'vitepress'
import type { Contributor } from './model.mts'
import { polygons } from './shape.mts'
import { checkTexts } from './text.mts'
import type { ListEntry } from './text.mts'
import type { Title } from './title.mts'

export interface ListData {
  entries: ListEntry[]
  /** The outline of the avatars, by title, and the circle they turn into. */
  shapes: Record<Title | 'circle', string>
}

declare const data: ListData
export { data }

export default defineLoader({
  // main.mts writes this file when the site is deployed, and avatars-main.mts the pictures next to it.
  // A build without them has an empty list.
  watch: ['../../public/contributors/contributors.json'],
  load([file]: string[]): ListData {
    checkTexts()
    const contributors: Contributor[] = file ? JSON.parse(readFileSync(file, 'utf8')) : []
    const hasAvatar = (no: number): boolean => existsSync(join(dirname(file), 'avatars', `${no}.webp`))
    return {
      entries: contributors.map(({ no, name, login, title, maintainer, since, repos, check }) => ({
        no,
        name,
        login,
        title,
        maintainer: maintainer || undefined,
        since,
        repos: repos.map(([repo]) => repo),
        check,
        avatar: hasAvatar(no) || undefined,
      })),
      shapes: polygons(),
    }
  },
})
