---
layout: page
sidebar: false
pageClass: contributors-page
---

<script setup>
import { data } from '../.vitepress/contributors/list.data.mts'
import ContributorList from '../.vitepress/theme/ContributorList.vue'
</script>

<ContributorList v-bind="data">

# Contributors

</ContributorList>
