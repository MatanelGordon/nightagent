<script lang="ts">
  import { words } from '../../lib/words';
  import LogsPage from '../../logs/page/LogsPage.svelte';

  export let title: string = words.activity;
</script>

<LogsPage {title} route="logs-step" scope="step" />
