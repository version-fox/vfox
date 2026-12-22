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

import { M3eShapeElement } from '@m3e/web/shape'
import { SHAPES, TITLES } from './title.mts'
import type { Title } from './title.mts'

/** The package has 300 points per shape. A third of them looks the same at the size of an avatar. */
const EVERY = 3

/**
 * The outlines of the avatars as CSS polygons. They come from the styles of
 * the m3e-shape element, so that the page does not need one element, and the
 * script behind it, for each avatar.
 */
export function polygons(): Record<Title | 'circle', string> {
  const css = [M3eShapeElement.styles].flat(3).map(String).join('\n')
  const outline = (shape: string): string => {
    const points = css.split(`:host([name="${shape}"])`)[1]?.match(/polygon\(([^)]+)\)/)?.[1].split(',')
    if (!points) throw new Error(`@m3e/web has no shape ${shape}`)
    return `polygon(${points.filter((_, index) => index % EVERY === 0).map(round).join(',')})`
  }
  const outlines = TITLES.map((title) => [title, outline(SHAPES[title])])
  return Object.fromEntries([...outlines, ['circle', outline('circle')]])
}

const round = (point: string): string =>
  point
    .trim()
    .split(/\s+/)
    .map((value) => `${Number(Number.parseFloat(value).toFixed(1))}%`)
    .join(' ')
