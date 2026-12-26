<script lang="ts">
  import Drawer from './Drawer.svelte';

  export let open = false;
  export let title: string;
  export let onclose: () => void = () => undefined;
</script>

<Drawer {open} {title} {onclose} wide><slot /></Drawer>
