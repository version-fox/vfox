<script setup>
import { data } from '../../.vitepress/contributors/list.data.mts'
import ContributorList from '../../.vitepress/theme/ContributorList.vue'
</script>

# 贡献者

<ContributorList :entries="data" />
