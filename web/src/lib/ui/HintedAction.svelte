<script lang="ts">
  export let hint: string;
</script>

<div class="inline-flex flex-col items-start [&:has(>.btn-quiet)>span]:pl-2.5">
  <slot />
  <span class="pr-2.5 text-[11px] text-faint">{hint}</span>
</div>
