<script lang="ts">
  import ViewerPage from './ViewerPage.svelte';
  import type { Fetcher } from '../../lib/timeline/run-data';
  export let title = 'Raw output';
  export let fetcher: Fetcher | undefined = undefined;
  export let poll = true;
</script>
<ViewerPage kind="raw" {title} {fetcher} {poll} />
