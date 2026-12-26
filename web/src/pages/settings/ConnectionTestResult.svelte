<script lang="ts">
  import { duration } from '../../lib/format';
  import Icon from '../../lib/ui/Icon.svelte';
  import { checkLabel } from './source-utils';

  type Result = {
    ok: boolean; message?: string; latency_ms?: number;
    checks?: Array<{ name: string; ok: boolean; detail?: string; latency_ms: number }>;
    warnings?: string[];
  };
  export let result: Result;
</script>

<div class="mt-3" role="status">
  <p class={result.ok ? 'font-semibold text-ok' : 'font-semibold text-bad'}>{result.ok ? 'It works' : 'It does not work yet'}</p>
  {#if result.message}<p class="mt-1 text-xs text-muted">{result.message}{#if result.latency_ms !== undefined}{' · '}{duration(result.latency_ms)}{/if}</p>{/if}
  {#if result.checks?.length}<ul class="mt-2 space-y-2">{#each result.checks as check}
    <li class="grid grid-cols-[18px_minmax(0,1fr)_auto] items-start gap-1.5"><Icon name={check.ok ? 'check' : 'x'} label={check.ok ? 'Passed' : 'Failed'} size={check.ok ? 'text-ok' : 'text-bad'} /><span>{checkLabel(check.name)}{#if check.detail}<span class={`block break-words text-xs ${check.ok ? 'text-muted' : 'text-bad'}`}>{check.detail}</span>{/if}</span><span class="font-mono text-xs text-faint">{duration(check.latency_ms)}</span></li>
  {/each}</ul>{/if}
  {#each result.warnings ?? [] as warning}<p class="mt-3 rounded-panel border border-warn/40 bg-warn/10 p-3 text-warn">{warning}</p>{/each}
</div>
