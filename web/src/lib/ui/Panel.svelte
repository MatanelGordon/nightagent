<script lang="ts">
  export let label: string;
  export let padded = true;
</script>

<section class={`panel${padded ? ' p-4' : ''}`} aria-label={label}>
  <slot />
</section>
