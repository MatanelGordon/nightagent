<script lang="ts">
  import Icon from '../../../lib/ui/Icon.svelte';
  import type { FoldersView } from './types';

  export let container: NonNullable<FoldersView['container']>;
  export let data: string;
  export let onVolume: boolean;

  $: volume = container.volumes.find((item) => data === item.path || data.startsWith(`${item.path}/`));
</script>

<div class="rounded-panel border border-line bg-ink-800 px-3 py-2.5 text-sm text-muted">
  <p><b class="font-semibold text-fg">NightAgent runs in {container.runtime}.</b> The paths on this page are paths inside the container.</p>
  <details class="group mt-1"><summary class="flex min-h-9 max-tab:min-h-11 cursor-pointer list-none items-center gap-1.5 [&::-webkit-details-marker]:hidden"><Icon name="chevron-right" size="size-3.5 group-open:rotate-90" />Where the files are on the {container.runtime} host</summary>
    <dl class="kv mb-2 mt-1">{#each container.volumes as item}<dt class="break-all font-mono">{item.path}</dt><dd>{#if item.name}the volume <span class="break-all font-mono">{item.name}</span>{:else if item.host}<span class="break-all font-mono">{item.host}</span>{:else}another file system{/if}</dd>{:else}<dt>Volumes</dt><dd>none, so every file is lost when the container is made again</dd>{/each}</dl>
    {#if container.runtime === 'Docker'}
      <p>{onVolume ? `To use ${volume?.host ? 'another folder' : 'a folder'} on the host, change the line` : 'To keep the Data folder on the host, add a volume'} in <span class="font-mono">docker-compose.yml</span> and run <code class="font-mono text-fg">docker compose up -d</code>:</p>
      <pre class="mt-1.5 overflow-x-auto rounded-ctl border border-line bg-ink-950 px-3 py-2 font-mono text-xs text-fg">volumes:
  - ./share:{volume?.path ?? data}</pre>
      <p class="help mt-1.5">Stop NightAgent and copy the files over first. Give user 10001 write access to the folder.</p>
    {:else}<p>To use other storage, change the volume where the container is described.</p>{/if}
  </details>
</div>
