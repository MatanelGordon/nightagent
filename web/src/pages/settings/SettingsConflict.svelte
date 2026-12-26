<script lang="ts">
  import Dialog from '../../lib/ui/Dialog.svelte';
  import { showValue } from './assistant';
  import { labelFor } from './metadata';
  import type { SettingChange } from './settings-save';

  export let changes: SettingChange[];
  export let onclose: () => void;
  export let onlatest: () => void;
  export let onmine: () => void;

  // The rows of the working hours read as words, as everywhere.
  const text = (key: string, value: unknown) => key === 'schedule.windows' ? showValue(key, value)
    : (Array.isArray(value) ? value.join(', ') : String(value ?? '')) || 'Empty';
</script>

<Dialog title="These settings changed in another tab or program" {onclose}>
  <p class="mt-2 text-muted">Nothing was saved yet. Choose which version to keep.</p>
  <ul class="mt-3 space-y-3">
    {#each changes as change (change.key)}
      <li class="border-t border-line pt-3">
        <p class="font-medium">{labelFor(change.key)}</p>
        {#if change.hidden}<p class="mt-1 text-muted">This value is hidden. It may have changed there too.</p>
        {:else}
          <dl class="kv mt-1">
            <dt>Latest</dt> <dd>{text(change.key, change.latest)}</dd>
            <dt>Mine</dt> <dd>{text(change.key, change.mine)}</dd>
          </dl>
        {/if}
      </li>
    {/each}
  </ul>
  <svelte:fragment slot="actions"><button type="button" class="btn max-tab:min-h-11" on:click={onlatest}>Use the latest version</button><button type="button" class="btn max-tab:min-h-11" on:click={onmine}>Keep mine</button></svelte:fragment>
</Dialog>
