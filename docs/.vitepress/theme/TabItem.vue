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
  <div v-show="isActive" :class="['tab-item', { active: isActive }]">
    <slot></slot>
  </div>
</template>

<script setup lang="ts">
import { computed, inject, type Ref } from 'vue'

const props = defineProps({
  label: {
    type: String,
    required: true
  }
})

const activeTab = inject<Ref<number>>('activeTab')
const tabs = inject<{ label: string }[]>('tabs')

// 计算当前 TabItem 的索引
const currentIndex = computed(() => {
  if (tabs) {
    return tabs.findIndex(tab => tab.label === props.label)
  }
  return 0
})

const isActive = computed(() => {
  return activeTab?.value === currentIndex.value
})
</script>

<style scoped>
.tab-item {
  display: none;
}

.tab-item.active {
  display: block;
}
</style>

