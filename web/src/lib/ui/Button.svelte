<script lang="ts">
  export let label: string;
  export let variant: 'primary' | 'outline' | 'quiet' = 'outline';
  export let type: 'button' | 'submit' | 'reset' = 'button';
  export let disabled = false;
  export let onclick: ((event: MouseEvent) => void) | undefined = undefined;

  $: classes = variant === 'primary' ? 'btn-primary' : variant === 'quiet' ? 'btn-quiet' : 'btn';
</script>

<button {type} class={classes} {disabled} on:click={onclick}>
  <slot />{label}
</button>
