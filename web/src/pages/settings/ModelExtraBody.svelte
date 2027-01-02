<script lang="ts">
  import { bodyProblem } from './model-extras';

  type Field = { key: string; label: string; help: string };

  export let field: Field;
  export let value: unknown = '';
  export let variable = '';
  export let error = '';
  export let onchange: (text: string) => void;

  $: id = `model-field-${field.key}`;
  $: text = typeof value === 'string' ? value : '';
  // The check runs while typing; a refusal of the service shows as the error.
  $: live = bodyProblem(text);
  $: shown = live || error;
  $: described = [shown && `${id}-error`, `${id}-help`].filter(Boolean).join(' ');
</script>

<div data-field={field.key} class="min-w-0 tab:col-span-2">
  <label class="label" for={id}>{field.label} <span class="font-normal text-faint">optional</span></label>
  {#if variable}
    <pre id={`${id}-text`} class="input mt-1 h-auto max-h-48 overflow-auto whitespace-pre-wrap break-all py-2 font-mono">{text || 'Empty'}</pre>
    <p id={`${id}-help`} class="help mt-1">Set by <span class="break-all font-mono">{variable}</span></p>
  {:else}
    <textarea {id} class="input mt-1 h-auto min-h-24 resize-y py-2 font-mono" rows="4" spellcheck="false" autocapitalize="off" autocomplete="off" aria-invalid={!!shown} aria-describedby={described} data-problem={!!shown} value={text} on:input={(event) => onchange(event.currentTarget.value)}></textarea>
    {#if shown}<p id={`${id}-error`} class="help mt-1 text-bad">{shown}</p>{/if}
    <p id={`${id}-help`} class="help mt-1">Merged into every chat request, for settings the server understands. Example: <span class="break-all font-mono">{'{"top_k": 20, "chat_template_kwargs": {"enable_thinking": false}}'}</span> It is not secret and is shown here as it is, so keep keys in the extra headers.</p>
  {/if}
</div>
