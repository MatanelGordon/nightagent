<script lang="ts">
  export let id: string;
  export let invalid = false;
  /** The saved or edited instructions. Empty means the shipped ones. */
  export let value: string;
  /** The text of the shipped instructions, or null while it is loading. */
  export let shipped: string | null = null;
  export let locked = false;
  export let max = 20000;
  export let oninput: (text: string) => void = () => undefined;

  $: shown = value !== '' ? value : shipped ?? '';
  $: custom = value !== '';
  function typed(event: Event & { currentTarget: HTMLTextAreaElement }) {
    const text = event.currentTarget.value;
    // Text that is the shipped text again is not an edit of its own.
    oninput(shipped !== null && text === shipped ? '' : text);
  }
</script>

<textarea {id} aria-invalid={invalid ? 'true' : undefined} data-key="assistant.prompt" class="input mt-1 h-auto min-h-[280px] resize-y bg-ink-950 py-3 font-mono text-[12px] leading-[1.65]" rows="16" value={shown} readonly={locked} aria-readonly={locked} maxlength={max} placeholder={shipped === null ? 'Loading the shipped instructions…' : ''} aria-describedby={`${id}-note`} on:input={typed}></textarea>
<div class="mt-1 flex flex-wrap items-center gap-2">
  <p id={`${id}-note`} class="help min-w-0 flex-1" data-prompt-note>{custom ? 'Your own instructions are used. Reset to default brings the shipped ones back.' : 'The shipped instructions are used. Change the text to use your own.'} {shown.length.toLocaleString('en-US')} of {max.toLocaleString('en-US')} characters.</p>
  <button type="button" class="btn" data-reset disabled={!custom || locked} on:click={() => oninput('')}>Reset to default</button>
</div>
