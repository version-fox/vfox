<script setup>
import { data } from '../.vitepress/contributors/list.data.mts'
import ContributorList from '../.vitepress/theme/ContributorList.vue'
</script>

# Contributors

<ContributorList :entries="data" />
