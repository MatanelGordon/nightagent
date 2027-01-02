<script lang="ts">
  // Where new files of a scheduled prompt go: the output_dir line of its front matter, read and written in the text.
  import { readKey, writeKey } from '../../lib/queue/front-matter';

  export let text: string;
  // The prompt works in a project, so the line has no effect and is shown only when it is there.
  export let inProject = false;
  export let onchange: (text: string) => void;
  export let error = '';

  // A folder of its own without text has no line yet: this keeps it selected while the person types.
  let chosen = false;
  const id = 'schedule-output';

  $: key = readKey(text, 'output_dir');
  $: value = key.state === 'set' ? key.value : '';
  $: if (key.state === 'unclear' || key.state === 'set' && !key.value) chosen = false;
  $: mode = key.state === 'set' && key.value || chosen ? 'own' : key.state === 'set' ? 'none' : 'settings';
  $: shown = !inProject || key.state !== 'missing';
  $: error = shown && mode === 'own' && value && !value.startsWith('/') ? 'Use a full path that starts with /.' : '';

  // An emptied path takes the line out of the text, and the field stays for the next one.
  function type(next: string) {
    chosen = !next;
    onchange(writeKey(text, 'output_dir', next || null));
  }
  function pick(next: string) {
    chosen = next === 'own';
    if (next === 'none') onchange(writeKey(text, 'output_dir', ''));
    else if (next === 'settings' || !value) onchange(writeKey(text, 'output_dir', null));
  }
</script>

{#if shown}
  <div class="mt-4">
    <label class="label block" for={id}>New files go to</label>
    <select {id} class="input mt-1" value={mode} disabled={key.state === 'unclear'} aria-describedby={key.state === 'unclear' ? `${id}-locked` : undefined} on:change={(event) => pick(event.currentTarget.value)}>
      <option value="settings">As in Settings</option>
      <option value="none">No folder: no note is added</option>
      <option value="own">A folder of its own</option>
    </select>
    {#if key.state === 'unclear'}<p id={`${id}-locked`} class="help mt-1">The prompt writes output_dir in a way that only the text can change.</p>{/if}
    {#if mode === 'own'}
      <label class="label mt-3 block" for={`${id}-dir`}>Folder for new files</label>
      <input id={`${id}-dir`} class="input mt-1 font-mono" {value} placeholder="/srv/reports" aria-invalid={error ? 'true' : undefined} aria-describedby={error ? `${id}-dir-error` : undefined} on:input={(event) => type(event.currentTarget.value)}>
      {#if error}<p id={`${id}-dir-error`} class="mt-1 text-xs text-bad" role="alert">{error}</p>{/if}
    {/if}
  </div>
{/if}
