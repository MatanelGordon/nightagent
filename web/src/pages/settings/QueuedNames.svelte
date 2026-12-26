<script lang="ts">
  export let names: string[];
</script>

<ul class="mt-2 max-h-40 divide-y divide-line overflow-y-auto rounded-ctl border border-line" aria-label="Prompts in the chain">{#each names as name}<li class="truncate px-3 py-1.5 font-mono text-[12px]">{name}</li>{/each}</ul>
