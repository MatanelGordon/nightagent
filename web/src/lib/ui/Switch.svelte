<script lang="ts">
  export let label: string;
  export let checked = false;
  export let disabled = false;
  export let title: string | undefined = undefined;
  export let onchange: (checked: boolean) => void = () => undefined;
  let classes = '';
  export { classes as class };
</script>

<button type="button" role="switch" aria-label={label} aria-checked={checked} {disabled} {title} {...$$restProps} class={`group inline-grid h-control w-11 flex-none place-items-center rounded-ctl max-[800px]:h-11 disabled:cursor-not-allowed disabled:opacity-50 ${classes}`} on:click={() => onchange(!checked)}><span class="flex h-[18px] w-8 items-center rounded-full border border-line-strong bg-ink-700 p-[2px] group-aria-checked:border-accent/50 group-aria-checked:bg-accent/25"><span class="size-3 rounded-full bg-faint transition-transform group-aria-checked:translate-x-[14px] group-aria-checked:bg-accent"></span></span></button>
