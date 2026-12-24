<script lang="ts">
  import LogsPage from '../../logs/page/LogsPage.svelte';

  export let title = 'Logs';
</script>

<LogsPage {title} route="logs-step" scope="step" />
