/*
 *
 *    Copyright 2026 Han Li and contributors
 *
 *    Licensed under the Apache License, Version 2.0 (the "License");
 *    you may not use this file except in compliance with the License.
 *    You may obtain a copy of the License at
 *
 *      http://www.apache.org/licenses/LICENSE-2.0
 *
 *    Unless required by applicable law or agreed to in writing, software
 *    distributed under the License is distributed on an "AS IS" BASIS,
 *    WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 *    See the License for the specific language governing permissions and
 *    limitations under the License.
 *
 */

/** How far outside the window a card can start or end and still be moved. */
const MARGIN = 200

const isNear = ({ top, bottom, height }: DOMRect): boolean => height > 0 && bottom > -MARGIN && top < innerHeight + MARGIN

/**
 * Moves the cards of a list from where they are to where an update puts them.
 * A card that comes from out of sight fades in instead, and so does every card
 * for people who prefer reduced motion. The styles hold the transitions.
 */
export async function reflow(list: HTMLElement, update: () => Promise<void>): Promise<void> {
  const cards = [...list.children] as HTMLElement[]
  const before = new Map(cards.map((card) => [card, card.getBoundingClientRect()]))
  for (const card of cards) {
    card.classList.remove('moving')
  }
  await update()
  const still = matchMedia('(prefers-reduced-motion: reduce)').matches
  const after = cards.map((card) => ({ card, to: card.getBoundingClientRect(), from: before.get(card)! })).filter(({ to }) => isNear(to))
  const moved = after.filter(({ from, to }) => !isNear(from) || from.left !== to.left || from.top !== to.top)
  for (const { card, from, to } of moved) {
    if (still || !isNear(from)) card.style.opacity = '0'
    else card.style.transform = `translate(${from.left - to.left}px, ${from.top - to.top}px)`
  }
  // Reading a size makes the browser take these positions as the start of the transition.
  void list.offsetHeight
  for (const { card } of moved) {
    card.classList.add('moving')
    card.style.opacity = ''
    card.style.transform = ''
  }
}
