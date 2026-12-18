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

import { readFileSync } from 'node:fs'
import { defineLoader } from 'vitepress'
import type { Contributor } from './model.mts'
import { checkTexts } from './text.mts'
import type { ListEntry } from './text.mts'

declare const data: ListEntry[]
export { data }

export default defineLoader({
  // main.mts writes this file when the site is deployed. A build without it has an empty list.
  watch: ['../../public/contributors/contributors.json'],
  load([file]: string[]): ListEntry[] {
    checkTexts()
    if (!file) return []
    const contributors: Contributor[] = JSON.parse(readFileSync(file, 'utf8'))
    return contributors.map(({ no, name, login, title, since, repos }) => ({ no, name, login, title, since, repos: repos.length }))
  },
})
