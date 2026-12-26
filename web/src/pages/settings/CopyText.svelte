<script lang="ts">
  export let label: string;
  export let text: string;
  let note = '';
  $: if (text) note = '';
  async function copy() {
    try { await navigator.clipboard.writeText(text); note = 'Copied.'; }
    catch { note = 'Select the text and copy it.'; } // A page over plain http has no clipboard.
  }
</script>

<div class="mt-2 min-w-0">
  <pre class="max-h-60 overflow-auto whitespace-pre-wrap break-all rounded-ctl border border-line bg-ink-950 p-3 font-mono text-[12px] leading-[1.6]" aria-label={label}>{text}</pre>
  <div class="mt-1 flex items-center gap-2"><button type="button" class="btn" aria-label={`Copy ${label}`} on:click={copy}>Copy</button><span class="help" role="status">{note}</span></div>
</div>
