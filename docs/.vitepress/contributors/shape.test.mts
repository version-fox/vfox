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

import { expect, it } from 'vitest'
import { en } from './en.mts'
import { polygons } from './shape.mts'
import { SHAPES, TITLES } from './title.mts'
import { zh } from './zh.mts'

const pointsOf = (polygon: string) =>
  polygon
    .slice('polygon('.length, -1)
    .split(',')
    .map((point) => point.split(' ').map(Number.parseFloat))

it('has the titles of the design, in its order, with their names and shapes', () => {
  expect(TITLES.map((title) => [en[title], zh[title], SHAPES[title]])).toEqual([
    ['Den Architect', '筑穴者', 'arch'],
    ['Trail Maker', '开路者', 'soft-burst'],
    ['Map Keeper', '守图人', 'gem'],
    ['Trail Guide', '引路人', 'slanted'],
    ['Toolsmith', '工具匠', 'hexagon'],
    ['Scout', '斥候', 'sunny'],
    ['Keen Eye', '慧眼', 'oval'],
    ['Nine-Tailed Fox', '九尾狐', '9-sided-cookie'],
  ])
})

it('gives every title an outline that can turn into the circle: the same number of points, inside the picture', () => {
  const shapes = polygons()

  expect(Object.keys(shapes)).toEqual([...TITLES, 'circle'])
  expect(new Set(Object.values(shapes)).size).toBe(TITLES.length + 1)
  for (const points of Object.values(shapes).map(pointsOf)) {
    expect(points).toHaveLength(100)
    expect(points.flat().every((value) => value >= 0 && value <= 100)).toBe(true)
  }
})

it('starts each outline near the point where the circle starts, so that it does not turn on the way', () => {
  const { circle, ...shapes } = polygons()
  const [[x, y]] = pointsOf(circle)

  for (const [title, polygon] of Object.entries(shapes)) {
    const [[startX, startY]] = pointsOf(polygon)
    expect(Math.hypot(startX - x, startY - y), title).toBeLessThan(25)
  }
})
