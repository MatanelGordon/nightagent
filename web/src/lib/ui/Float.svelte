<script lang="ts">
  export let label: string;
  export let role: 'dialog' | 'menu' | 'region' = 'region';
</script>

<div class="float" {role} aria-label={label}>
  <slot />
</div>
