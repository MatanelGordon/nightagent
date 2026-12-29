<script lang="ts">
  import { firstPage } from '../../lib/router';
  import Empty from '../../lib/ui/Empty.svelte';

  export let title = 'Page not found';
</script>

<section data-route="not-found" aria-label={title} class="min-w-0">
  <h1 class="sr-only">{title}</h1>
  <Empty {title} description="This address does not lead to a page of NightAgent."><a class="btn-quiet mt-3" href={firstPage}>Go to Prompts</a></Empty>
</section>
