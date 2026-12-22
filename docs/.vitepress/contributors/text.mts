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

import { en } from './en.mts'
import type { Title } from './title.mts'
import { zh } from './zh.mts'

/** The texts of the contributors page. en.mts and zh.mts each have every key. */
export type Texts = Record<keyof typeof en, string>

/** What the page shows of a contributor. */
export interface ListEntry {
  no: number
  name: string
  login?: string
  title: Title
  maintainer?: true
  since: string
  repos: string[]
  check: string
  /** Whether the build has the avatar. */
  avatar?: true
}

const NUMBER_DIGITS = 4

/** Stops the build when a text exists in one language only. */
export function checkTexts(texts: Record<string, object> = { en, zh }): void {
  const keys = new Set(Object.values(texts).flatMap(Object.keys))
  for (const [language, text] of Object.entries(texts)) {
    const missing = [...keys].filter((key) => !(key in text))
    if (missing.length > 0) throw new Error(`Contributors page: the ${language} texts have no ${missing.join(', ')}`)
  }
}

export const textsOf = (lang: string): Texts => (lang.startsWith('zh') ? zh : en)

/** Puts values into the {placeholders} of a text. A placeholder without a value stays. */
export function fill(text: string, values: Record<string, string | number>): string {
  return text.replace(/\{(\w+)\}/g, (placeholder, key: string) => String(values[key] ?? placeholder))
}

export const cardNumber = (no: number): string => String(no).padStart(NUMBER_DIGITS, '0')

/** Writes what the page says about a contributor in a language. */
export function writer(lang: string) {
  const texts = textsOf(lang)
  const plural = new Intl.PluralRules(lang)
  const month = (length: 'long' | 'short') => new Intl.DateTimeFormat(lang, { month: length, timeZone: 'UTC' })
  const long = month('long')
  const short = month('short')
  const values = ({ no, title, since, repos }: ListEntry) => {
    const date = new Date(since)
    return {
      no: cardNumber(no),
      title: texts[title],
      year: date.getUTCFullYear(),
      month: date.getUTCMonth() + 1,
      monthName: long.format(date),
      monthShort: short.format(date),
      repositories: fill(plural.select(repos.length) === 'one' ? texts.repository : texts.repositories, { count: repos.length }),
    }
  }
  return {
    /** The text version of a card, with {name} left for the caller to fill. */
    describe: (entry: ListEntry): string => fill(texts.entry, values(entry)),
    /** The line on the card. */
    line: (entry: ListEntry): string => fill(texts.line, values(entry)),
  }
}
