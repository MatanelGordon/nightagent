<script lang="ts">
  import { requestJSON } from '../../lib/api';
  import Icon from '../../lib/ui/Icon.svelte';
  import { fullValue, showValue, type AssistChange, type AssistInfo, type AssistResult } from './assistant';
  import { describeFor, labelFor, type SectionID, type SettingsValues } from './metadata';

  /** What the service says about the assistant. Null until the panel is opened. */
  export let info: AssistInfo | null = null;
  export let infoError = '';
  export let values: SettingsValues;
  export let environment: Record<string, string> = {};
  export let section: SectionID = 'schedule';
  /** Fills the chosen values into the form as unsaved edits. Returns what to tell the owner. */
  export let onapply: (changes: AssistChange[]) => string = () => '';
  export let onopen: () => void = () => undefined;
  export let onprompt: () => void = () => undefined;

  let open = false;
  let request = '';
  let busy = false;
  let error = '';
  let result: AssistResult | null = null;
  let chosen = new Set<string>();
  let applied = '';
  let asked = '';

  const valueOf = (key: string) => { const [group, name] = key.split('.'); return values[group]?.[name]; };
  $: limit = info?.request_chars ?? 2000;
  $: canAsk = !busy && request.trim() !== '' && request.length <= limit && (info === null || info.ready);
  $: start = proposed('schedule.start') ?? valueOf('schedule.start');
  $: describe = Object.fromEntries(Object.entries(values).flatMap(([group, items]) => Object.keys(items).map((name) => [`${group}.${name}`, describeFor(`${group}.${name}`)])));

  function proposed(key: string) { return result?.changes.find((change) => change.key === key)?.value; }
  function toggled(event: Event & { currentTarget: HTMLDetailsElement }) {
    open = event.currentTarget.open;
    if (open) onopen();
  }
  async function generate() {
    if (!canAsk) return;
    busy = true; error = ''; applied = ''; result = null; asked = request.trim();
    try {
      const answer = await requestJSON<AssistResult>('settings/assist', { method: 'POST', body: { request: asked, section, describe } });
      result = { changes: answer.changes ?? [], rejected: answer.rejected ?? [], note: answer.note ?? '', model: answer.model };
      chosen = new Set(result.changes.map((change) => change.key).filter((key) => !environment[key]));
    } catch (reason) {
      error = reason instanceof Error ? reason.message : String(reason);
    } finally { busy = false; }
  }
  function toggle(key: string, on: boolean) {
    const next = new Set(chosen);
    if (on) next.add(key); else next.delete(key);
    chosen = next;
  }
  function apply() {
    if (!result) return;
    const picked = result.changes.filter((change) => chosen.has(change.key) && !environment[change.key]);
    if (!picked.length) return;
    applied = onapply(picked);
    result = null;
    chosen = new Set();
  }
  function dismiss() { result = null; error = ''; chosen = new Set(); }
  function keydown(event: KeyboardEvent) {
    if (event.key === 'Enter' && (event.ctrlKey || event.metaKey)) { event.preventDefault(); void generate(); }
  }
</script>

<details class="panel" data-assistant open={open} on:toggle={toggled}>
  <summary class="flex min-h-11 cursor-pointer list-none items-center gap-2 px-4 py-2 [&::-webkit-details-marker]:hidden">
    <Icon name="chevron-right" size={`transition-transform ${open ? 'rotate-90' : ''}`} />
    <span class="min-w-0 flex-1"><span class="block font-semibold">Settings assistant</span><span class="block text-[12px] text-muted">Say what you want in your own words. It proposes values for the form. Nothing is saved until you press Save.</span></span>
  </summary>
  <div class="border-t border-line px-4 pb-4 pt-3">
    {#if infoError}<p class="rounded-panel border border-bad/40 bg-bad/10 px-3 py-2 text-bad" role="alert">{infoError}</p>
    {:else if info && !info.ready}
      <p class="rounded-panel border border-warn/40 bg-warn/10 px-3 py-2 text-warn" role="status" data-not-ready>{info.reason}</p>
    {/if}
    <label class="label block" for="assistant-request">What should the settings do?</label>
    <textarea id="assistant-request" class="input mt-1 h-auto min-h-[84px] resize-y py-2" rows="3" maxlength={limit} bind:value={request} on:keydown={keydown} placeholder="Run every weekday from 10pm to 6am and retry 3 times" aria-describedby="assistant-help"></textarea>
    <div class="mt-2 flex flex-wrap items-center gap-2">
      <button type="button" class="btn-primary" disabled={!canAsk} on:click={generate}>{busy ? 'Generating…' : 'Generate'}</button>
      <p id="assistant-help" class="help min-w-0 flex-1">{#if info?.model}It asks {info.model}{info.host ? ` at ${info.host}` : ''}.{' '}{/if}Only the settings it may change, with their values, are sent. Never a secret.
        <button type="button" class="underline hover:text-fg" on:click={onprompt}>Edit its instructions</button></p>
    </div>
    <div aria-live="polite">
      {#if busy}<p class="mt-3 text-muted" role="status">Asking the model…</p>{/if}
      {#if error}<p class="mt-3 rounded-panel border border-bad/40 bg-bad/10 px-3 py-2 text-bad" role="alert" data-assist-error>{error}</p>{/if}
      {#if applied}<p class="mt-3 text-ok" role="status" data-applied>{applied}</p>{/if}
    </div>
    {#if result}
      <div class="mt-4" data-result>
        {#if result.note}<p class="rounded-panel border border-line bg-ink-850 px-3 py-2 text-muted" data-assist-note>{result.note}</p>{/if}
        {#if result.changes.length}
          <h3 class="mt-4 text-[13px] font-semibold">Proposed changes</h3>
          <ul class="mt-2 divide-y divide-line overflow-hidden rounded-panel border border-line" aria-label="Proposed changes">
            {#each result.changes as change (change.key)}
              {@const locked = !!environment[change.key]}
              <li class="bg-ink-850"><label class="flex cursor-pointer items-start gap-3 p-3"><input type="checkbox" class="mt-0.5 size-5 flex-none" aria-label={`Apply ${labelFor(change.key)}`} checked={chosen.has(change.key) && !locked} disabled={locked} on:change={(event) => toggle(change.key, event.currentTarget.checked)}>
                <span class="min-w-0 flex-1"><span class="flex flex-wrap items-baseline gap-x-2"><span class="font-medium">{labelFor(change.key)}</span><span class="font-mono text-[11px] text-faint">{change.key}</span></span>
                  <span class="mt-0.5 block break-words text-[13px]"><span class="text-muted" data-from>{showValue(change.key, valueOf(change.key), valueOf('schedule.start'))}</span> <span aria-hidden="true">→</span><span class="sr-only"> becomes </span> <span class="font-medium text-accent" data-to title={fullValue(change.value)}>{showValue(change.key, change.value, start)}</span></span>
                  {#if change.reason}<span class="mt-0.5 block text-[12px] text-muted">{change.reason}</span>{/if}</span></label></li>
            {/each}
          </ul>
          <div class="mt-3 flex flex-wrap items-center gap-2">
            <button type="button" class="btn-primary" disabled={!chosen.size} on:click={apply}>Apply to form{chosen.size ? ` (${chosen.size})` : ''}</button>
            <button type="button" class="btn-quiet" on:click={dismiss}>Dismiss</button>
            <span class="help">They go into the form as unsaved changes.</span>
          </div>
        {:else if !result.note}<p class="mt-3 text-muted" data-nothing>The assistant found nothing to change for “{asked}”.</p>{/if}
        {#if result.rejected.length}
          <h3 class="mt-4 text-[13px] font-semibold">Not changed</h3>
          <ul class="mt-2 space-y-1.5" aria-label="Not changed">
            {#each result.rejected as item}<li class="text-[12.5px] text-muted"><span class="font-mono text-faint">{item.key || '(no setting)'}</span> {item.reason}</li>{/each}
          </ul>
        {/if}
        {#if !result.changes.length}<div class="mt-3"><button type="button" class="btn-quiet" on:click={dismiss}>Dismiss</button></div>{/if}
      </div>
    {/if}
  </div>
</details>
