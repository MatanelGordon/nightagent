<script lang="ts">
  import Dialog from '../../lib/ui/Dialog.svelte';
  import { showValue } from './assistant';
  import { rowsInForce } from './hours-windows';
  import { labelFor, type SettingsValues } from './metadata';
  import { valueIn, type SettingChange } from './settings-save';

  export let changes: SettingChange[];
  /** The settings as the service has them now. */
  export let latest: SettingsValues;
  /** The settings as this form would save them. */
  export let mine: SettingsValues;
  export let onclose: () => void;
  export let onlatest: () => void;
  export let onmine: () => void;

  // The working hours are one entry, said as the rows in force: the rows, or Simple as its one row.
  const text = ({ keys: [key, ...more] }: SettingChange, values: SettingsValues) => {
    if (more.length) return showValue('schedule.windows', rowsInForce(values.schedule));
    const value = valueIn(values, key);
    return (Array.isArray(value) ? value.join(', ') : String(value ?? '')) || 'Empty';
  };
</script>

<Dialog title="These settings changed in another tab or program" {onclose}>
  <p class="mt-2 text-muted">Nothing was saved yet. Choose which version to keep.</p>
  <ul class="mt-3 space-y-3">
    {#each changes as change (change.keys[0])}
      <li class="border-t border-line pt-3">
        <p class="font-medium">{change.keys.length > 1 ? 'Working hours' : labelFor(change.keys[0])}</p>
        {#if change.hidden}<p class="mt-1 text-muted">This value is hidden. It may have changed there too.</p>
        {:else}
          <dl class="kv mt-1">
            <dt>Latest</dt> <dd>{text(change, latest)}</dd>
            <dt>Mine</dt> <dd>{text(change, mine)}</dd>
          </dl>
        {/if}
      </li>
    {/each}
  </ul>
  <svelte:fragment slot="actions"><button type="button" class="btn max-tab:min-h-11" on:click={onlatest}>Use the latest version</button><button type="button" class="btn max-tab:min-h-11" on:click={onmine}>Keep mine</button></svelte:fragment>
</Dialog>
