<script lang="ts">
  import Popover from '../../lib/ui/Popover.svelte';

  export let id: string;
  export let label: string;
  export let help = '';
</script>

<div class="flex min-h-6 items-center gap-1 desk:h-8">
  <label class="label" for={id}>{label}</label>
  {#if help}<span data-setting-help class="-my-1.5 [&_button]:size-11 tab:my-0 tab:[&_button]:size-8"><Popover label={`About ${label}`} title={label} text={help} /></span>{/if}
  <slot />
</div>
