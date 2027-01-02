<script lang="ts">
  export let name: string;
  export let label: string | undefined = undefined;
  export let size = '';
</script>

<svg
  class:i={true}
  class={size}
  role={label ? 'img' : undefined}
  aria-label={label}
  aria-hidden={label ? undefined : 'true'}
  focusable="false"
>
  <use href={`#i-${name}`}></use>
</svg>
