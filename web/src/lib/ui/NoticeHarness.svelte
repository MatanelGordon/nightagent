<script lang="ts">
  // For the tests: a page that puts its error text into the banner.
  import Notice from './Notice.svelte';

  export let text = '';
  export let action = '';
  export let onclick: (() => void) | undefined = undefined;
</script>

<Notice class="mt-4" {action} {onclick}><p>{text}</p></Notice>
