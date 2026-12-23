<script lang="ts">
  import type { HashRouter } from './index';
  export let router: HashRouter;
</script>

{#if $router.id === 'runs'}
  <div data-page="long">Runs</div>
{:else}
  <div data-page="short">{$router.title}</div>
{/if}
