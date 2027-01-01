<!--
  ~ Copyright 2026 Han Li and contributors
  ~
  ~ Licensed under the Apache License, Version 2.0 (the "License");
  ~ you may not use this file except in compliance with the License.
  ~ You may obtain a copy of the License at
  ~
  ~   http://www.apache.org/licenses/LICENSE-2.0
  ~
  ~ Unless required by applicable law or agreed to in writing, software
  ~ distributed under the License is distributed on an "AS IS" BASIS,
  ~ WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
  ~ See the License for the specific language governing permissions and
  ~ limitations under the License.
-->

<template>
  <main class="contributors" :style="outlines">
    <slot />
    <p class="headline">
      {{ texts.headline }}<em>{{ texts.headlineEnd }}</em>
    </p>
    <p v-if="entries.length === 0">{{ texts.empty }}</p>
    <template v-else>
      <p>{{ fill(texts.count, { count: entries.length }) }}</p>
      <div class="controls">
        <template v-if="controls === 'ready'">
          <m3e-search-bar clearable :clear-label="texts.clear">
            <span slot="leading" class="icon icon-search"></span>
            <input ref="search" v-model="view.query" slot="input" :aria-label="texts.search" :placeholder="texts.search" />
          </m3e-search-bar>
          <m3e-segmented-button :aria-label="texts.sort" @change="view.sort = $event.currentTarget.value">
            <m3e-button-segment v-for="sort in SORTS" :key="sort" :value="sort" :checked="view.sort === sort">
              {{ texts[sort] }}
            </m3e-button-segment>
          </m3e-segmented-button>
          <div ref="titles" class="titles" @scroll="noteScroll">
            <m3e-filter-chip-set
              hide-selection-indicator
              :aria-label="texts.titles"
              @beforeinput="$event.target.selected && $event.preventDefault()"
              @change="view.title = $event.currentTarget.value"
            >
              <m3e-filter-chip v-for="title in ['', ...TITLES] as const" :key="title" :value="title" :selected="view.title === title" @click="away = false">
                <span slot="icon" :class="['icon', `icon-${title || 'everyone'}`]"></span>{{ texts[title || 'everyone'] }}
              </m3e-filter-chip>
            </m3e-filter-chip-set>
          </div>
        </template>
      </div>
      <p class="shown" role="status">
        <span :class="{ text: shown.size === entries.length }">{{ fill(texts.shown, { shown: shown.size, count: entries.length }) }}</span>
      </p>
      <p v-if="shown.size === 0" class="nobody">
        {{ texts.nobody }} <button type="button" @click="reset">{{ texts.reset }}</button>
      </p>
      <ul ref="list">
        <li v-for="card in ordered" v-show="shown.has(card.no)" :key="card.no" v-memo="[shown.has(card.no), broken.has(card.no), lang]">
          <component :is="card.href ? 'a' : 'div'" class="card" v-bind="card.href && { href: card.href, target: '_blank', rel: 'noreferrer' }">
            <span class="text">{{ card.before }}<bdi>{{ card.name }}</bdi>{{ card.handle }}{{ card.after }}</span>
            <span class="face" aria-hidden="true">
              <span class="brand">vfox</span>
              <span class="title"><span :class="['icon', `icon-${card.title}`]"></span>{{ texts[card.title] }}</span>
              <span class="avatar" :style="{ '--shape': `var(--shape-${card.title})` }">
                <img
                  v-if="card.avatar && !broken.has(card.no)"
                  :src="card.avatar"
                  alt=""
                  width="160"
                  height="160"
                  loading="lazy"
                  decoding="async"
                  @error="broken.add(card.no)"
                />
                <template v-else>{{ card.initial }}</template>
              </span>
              <span class="who">
                <span class="number"><small>No.</small> {{ card.number }}</span>
                <bdi class="name">{{ card.name }}</bdi>
                <span v-if="card.login" class="login">@{{ card.login }}</span>
              </span>
              <span class="line">{{ card.line }}</span>
              <span class="check">{{ card.check }}</span>
              <span v-if="card.maintainer" class="ribbon">{{ texts.maintainer }}</span>
            </span>
          </component>
        </li>
      </ul>
    </template>
    <component :is="'style'">{{ fonts }}</component>
  </main>
</template>

<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import { useData, useRouter, withBase } from 'vitepress'
import type { ListData } from '../contributors/list.data.mts'
import { cardNumber, fill, textsOf, writer } from '../contributors/text.mts'
import { TITLES } from '../contributors/title.mts'
import { arrange, parseView, SORTS, toQuery } from '../contributors/view.mts'
import type { View } from '../contributors/view.mts'
import { reflow } from './reflow'
import './contributors.css'

/** Safari allows 100 changes of the address in 30 seconds. */
const TYPING_DELAY_MS = 300

const props = defineProps<ListData>()
const { lang } = useData()
const texts = computed(() => textsOf(lang.value))
const outlines = computed(() => Object.fromEntries(Object.entries(props.shapes).map(([title, polygon]) => [`--shape-${title}`, polygon])))

const cards = computed(() => {
  const write = writer(lang.value)
  return new Map(
    props.entries.map((entry) => {
      const { no, name, login, title, check, maintainer } = entry
      const [before, after] = write.describe(entry).split('{name}')
      const card = {
        no,
        name,
        login,
        title,
        check,
        maintainer,
        before,
        after: maintainer ? `${after} (${texts.value.maintainer})` : after,
        href: login && `https://github.com/${login}`,
        handle: login && login !== name ? ` (@${login})` : '',
        number: cardNumber(no),
        line: write.line(entry),
        initial: [...name][0]?.toUpperCase(),
        avatar: entry.avatar && withBase(`/contributors/avatars/${no}.webp`),
      }
      return [no, card]
    }),
  )
})

const view = reactive<View>(parseView(''))
const list = ref<HTMLElement>()
const search = ref<HTMLInputElement>()
const titles = ref<HTMLElement>()
/** Everyone in the chosen order. The people whom the view leaves out are hidden, which is cheaper than taking their cards away. */
const ordered = computed(() => arrange(props.entries, { query: '', title: '', sort: view.sort }, lang.value).map(({ no }) => cards.value.get(no)!))
const shown = computed(() => new Set(arrange(props.entries, view, lang.value).map(({ no }) => no)))

/** Without JavaScript, or when they do not load, the page has no controls. */
const controls = ref<'loading' | 'ready' | 'missing'>('loading')

/** The path of this page. While the next page loads, the address already has the path of that one. */
let page: string
const readAddress = () => {
  page = location.pathname
  // Nobody could change the view without the controls, so everyone is shown.
  Object.assign(view, parseView(controls.value === 'missing' ? '' : location.search))
}

let addressTimer: ReturnType<typeof setTimeout>
const writeAddress = () => {
  clearTimeout(addressTimer)
  if (controls.value !== 'ready' || location.pathname !== page) return
  history.replaceState(history.state, '', page + toQuery(location.search, view) + location.hash)
}
watch(() => [view.title, view.sort], writeAddress)
watch(() => view.query, () => {
  clearTimeout(addressTimer)
  addressTimer = setTimeout(writeAddress, TYPING_DELAY_MS)
})

onMounted(async () => {
  readAddress()
  const loaded = await Promise.all([import('@m3e/web/search'), import('@m3e/web/segmented-button'), import('@m3e/web/chips')]).then(
    () => true,
    () => false,
  )
  controls.value = loaded ? 'ready' : 'missing'
  if (!loaded) return readAddress()
  await nextTick()
  showTitle()
})

/** The font rules, which only this page loads. As text, because VitePress would take a second stylesheet file for the one of the site. */
const fonts = ref('')
onMounted(async () => {
  const file = lang.value.startsWith('zh') ? import('./contributors-fonts-zh.css?inline') : import('./contributors-fonts.css?inline')
  fonts.value = (await file).default
})
watch([controls, fonts], async () => {
  await nextTick()
  titles.value?.getBoundingClientRect()
  await document.fonts.ready
  keepTitle()
}, { flush: 'post' })
// WebKit can call the fonts ready before they are in, and a phone can be turned.
watch(titles, (row) => {
  if (!row) return
  const observer = new ResizeObserver(keepTitle)
  observer.observe(row)
  observer.observe(row.firstElementChild!)
})

/** The cards whose avatar does not load. They show the initial. */
const broken = reactive(new Set<number>())
onMounted(() => {
  // An avatar near the top can fail before the page listens.
  for (const image of list.value?.querySelectorAll('img') ?? []) {
    if (image.complete && !image.naturalWidth) image.dispatchEvent(new Event('error'))
  }
})

const router = useRouter()
const { onBeforeRouteChange, onAfterRouteChange } = router
router.onBeforeRouteChange = async (to) => {
  if ((await onBeforeRouteChange?.(to)) === false) return false
  writeAddress()
  // The language menu links to the page in the other language without the view.
  const next = new URL(to, location.href)
  if (next.search || next.pathname === page || !next.pathname.endsWith('/contributors/')) return
  next.search = location.search
  if (!next.search) return
  router.go(next.href)
  return false
}
// A link to this page, such as the one in the navigation, changes the address and keeps the component.
router.onAfterRouteChange = async (to) => {
  await onAfterRouteChange?.(to)
  readAddress()
  await nextTick()
  showTitle()
}

onBeforeUnmount(() => {
  Object.assign(router, { onBeforeRouteChange, onAfterRouteChange })
})

watch([ordered, shown], () => {
  if (controls.value === 'ready' && list.value) reflow(list.value, nextTick)
})

/** On a phone the titles are one row that scrolls, and a link can choose one that is out of sight. */
function showTitle() {
  away = false
  const chip = titles.value?.querySelector('[selected]')
  if (chip) titles.value!.scrollLeft += chip.getBoundingClientRect().left - titles.value!.getBoundingClientRect().left - 16
}

/** How far the row has to scroll until the chosen title is in view. */
const missing = () => {
  const row = titles.value?.getBoundingClientRect()
  const chip = titles.value?.querySelector('[selected]')?.getBoundingClientRect()
  if (!row || !chip) return 0
  const left = chip.left - row.left - 16
  const right = chip.right - row.right + 16
  return left < -16 ? left : right > 16 ? Math.min(left, right) : 0
}

/** Whether the visitor has scrolled the chosen title out of view. */
let away = false

/** The widths of the row and of what is in it. */
const widths = () => `${titles.value?.clientWidth} ${titles.value?.scrollWidth}`
let seenWidths = ''

/** Brings the title back when new widths have cut it off, and no further than that. */
function keepTitle() {
  seenWidths = widths()
  if (!away && titles.value) titles.value.scrollLeft += missing()
}

function noteScroll() {
  // With new widths it can be the browser that has scrolled the row. Positions are rounded.
  if (widths() === seenWidths) away = Math.abs(missing()) > 1
}

function reset() {
  view.query = ''
  view.title = ''
  if (titles.value) titles.value.scrollLeft = 0
  search.value?.focus()
}
</script>
