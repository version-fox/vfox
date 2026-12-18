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
  <p v-if="entries.length === 0">{{ texts.empty }}</p>
  <template v-else>
    <p>{{ fill(texts.count, { count: entries.length }) }}</p>
    <ul>
      <li v-for="entry in lines" :key="entry.no">
        {{ entry.before }}<a v-if="entry.href" :href="entry.href" target="_blank" rel="noreferrer"
          ><bdi>{{ entry.name }}</bdi>{{ entry.handle }}</a
        ><bdi v-else>{{ entry.name }}</bdi>{{ entry.after }}
      </li>
    </ul>
  </template>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useData } from 'vitepress'
import { describe, fill, textsOf } from '../contributors/text.mts'
import type { ListEntry } from '../contributors/text.mts'

const props = defineProps<{ entries: ListEntry[] }>()
const { lang } = useData()
const texts = computed(() => textsOf(lang.value))
const lines = computed(() =>
  props.entries.map((entry) => {
    const { no, name, login } = entry
    const [before, after] = describe(entry, lang.value).split('{name}')
    return {
      no,
      name,
      before,
      after,
      href: login && `https://github.com/${login}`,
      handle: login && login !== name ? ` (@${login})` : '',
    }
  }),
)
</script>
