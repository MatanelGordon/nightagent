<script lang="ts">
  type KvItem = { term: string; description: string };
  export let items: KvItem[] = [];
</script>

<dl class="kv">
  {#each items as item}
    <dt>{item.term}</dt><dd>{item.description}</dd>
  {/each}
  <slot />
</dl>
