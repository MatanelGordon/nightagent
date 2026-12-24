<script lang="ts">
  import Icon from './Icon.svelte';

  export let label: string;
  export let icon: string;
  export let disabled = false;
  export let pressed: boolean | undefined = undefined;
  export let onclick: ((event: MouseEvent) => void) | undefined = undefined;
</script>

<button
  type="button"
  class="btn-icon"
  aria-label={label}
  aria-pressed={pressed}
  title={label}
  {disabled}
  on:click={onclick}
>
  <Icon name={icon} />
</button>
