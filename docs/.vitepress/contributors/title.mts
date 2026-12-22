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

/** Every title, in the order of the title table of the design, with the shape that its avatars have. */
export const SHAPES = {
  'den-architect': 'arch',
  'trail-maker': 'soft-burst',
  'map-keeper': 'gem',
  'trail-guide': 'slanted',
  toolsmith: 'hexagon',
  scout: 'sunny',
  'keen-eye': 'oval',
  'nine-tailed-fox': '9-sided-cookie',
} as const

export type Title = keyof typeof SHAPES

export const TITLES = Object.keys(SHAPES) as Title[]
