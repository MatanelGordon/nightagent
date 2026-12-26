<script lang="ts">
  export let label: string;
  export let variant: 'primary' | 'secondary' | 'ghost' | 'danger' | 'outline' | 'quiet' = 'secondary';
  export let size: 'compact' | 'default' = 'default';
  export let type: 'button' | 'submit' | 'reset' = 'button';
  export let disabled = false;
  export let onclick: ((event: MouseEvent) => void) | undefined = undefined;

  const variants = { primary: 'btn-primary', secondary: 'btn', ghost: 'btn-quiet', danger: 'btn-danger', outline: 'btn', quiet: 'btn-quiet' };
  $: classes = variants[variant];
</script>

<button {type} class={classes} class:control-compact={size === 'compact'} {disabled} on:click={onclick}>
  <slot />{label}
</button>
