<script lang="ts">
  // The History tab of Prompts. Owner: p2-history-ui (.plan/svelte-ui/plan.md, history U1–U4, U9).
  // The Prompts page renders it for #prompts/history and #prompts/history/<run>/<step>.
  // params: the route's params (run and step when one entry's details are open).
  // onschedule: opens Add a prompt at step 2 with these kept copies as the file
  // (scheduling S13; several steps go to history_steps).
  import Empty from '../../../lib/ui/Empty.svelte';

  export let params: Record<string, string> = {};
  export let onschedule: (pick: { run: string; steps: string[] }) => void = () => {};
  $: void params;
  $: void onschedule;
</script>

<Empty title="History is ready for its page" description="Past prompts, reruns and details will appear in this slot." />
