<script lang="ts">
  import ViewerPage from './ViewerPage.svelte';
  import type { Fetcher } from '../../lib/timeline/run-data';
  export let title = 'Report';
  export let fetcher: Fetcher | undefined = undefined;
  export let poll = true;
</script>
<ViewerPage kind="report" {title} {fetcher} {poll} />
