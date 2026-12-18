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

// Collects the contributors of the organization and writes the two files the
// site publishes under /contributors/. Run it from a full clone, with a token
// in GITHUB_TOKEN: npm run docs:contributors

import { execFileSync } from 'node:child_process'
import { existsSync, mkdirSync, readFileSync, writeFileSync } from 'node:fs'
import { join } from 'node:path'
import { collect } from './collect.mts'
import { contributors } from './contributors.mts'
import { createGraphql } from './github.mts'
import { LOG_ARGUMENTS, parseLog } from './history.mts'
import { parseSeed, readPublished, serialize } from './number.mts'

const ORG = 'version-fox'
const SITE = 'https://vfox.dev'
const GRAPHQL_URL = process.env.GITHUB_GRAPHQL_URL ?? 'https://api.github.com/graphql'

const docs = join(import.meta.dirname, '../..')
const output = join(docs, 'public/contributors')
const mailmap = join(docs, '../.mailmap')

const git = (...args: string[]): string => execFileSync('git', args, { cwd: docs, encoding: 'utf8', maxBuffer: 1024 ** 3 })

const token = process.env.GITHUB_TOKEN
if (!token) throw new Error('GITHUB_TOKEN is not set')
// Which commits only change docs, and which release shipped a commit first, come from the local history.
if (git('rev-parse', '--is-shallow-repository').trim() === 'true') {
  throw new Error('The contributors page needs the full history of the repository (fetch-depth: 0)')
}

const published = await readPublished(fetch, SITE)
const result = contributors({
  collected: await collect(createGraphql(GRAPHQL_URL, token), ORG),
  history: parseLog(git(...LOG_ARGUMENTS)),
  mailmap: existsSync(mailmap) ? readFileSync(mailmap, 'utf8') : '',
  exclude: readFileSync(join(docs, 'contributors/exclude.txt'), 'utf8'),
  seed: parseSeed(readFileSync(join(docs, 'contributors/numbers.txt'), 'utf8')),
  published,
})

mkdirSync(output, { recursive: true })
writeFileSync(join(output, 'contributors.json'), `${JSON.stringify(result.contributors)}\n`)
writeFileSync(join(output, 'numbers.json'), serialize(result.numbers))
console.log(
  `${result.contributors.length} contributors, ${result.numbers.size} numbers`,
  published ? `(${result.numbers.size - published.size} new)` : '(first deployment: started from numbers.txt)',
)
