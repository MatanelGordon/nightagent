<script lang="ts">
  import { displayZone } from '../../lib/format';
  import { writable, type Writable } from 'svelte/store';
  import { actionErrorDetail, notify, resolve } from '../../lib/notices';
  import { copyNow, type Fetcher, type Source } from '../../lib/sources';
  import { copyView, type CopyAttempt, type CopyKind } from './copy';
  import type { HistoryStep } from './presentation';

  export let run: string;
  export let step: HistoryStep;
  export let sources: Source[] | null;
  // brief leaves out why a copy failed, for a narrow place; the Step page tells it.
  export let brief = false;
  export let fetcher: Fetcher | undefined = undefined;
  // onchanged reads the run and the sources again; the button stays busy until the new state is on screen.
  export let onchanged: () => Promise<void> = async () => undefined;

  // attempts is given by a page that shows the copy in another place when its width changes: a request that is
  // under way, and its refusal, then go along.
  export let attempts: Writable<Record<string, CopyAttempt>> = writable({});

  const idle: CopyAttempt = { busy: false, problem: '' };
  const note = (id: string, patch: Partial<CopyAttempt>) => attempts.update((all) => ({ ...all, [id]: { ...idle, ...all[id], ...patch } }));

  const dots: Record<CopyKind, string> = {
    none: 'border border-faint', waiting: 'bg-warn', held: 'bg-faint', copying: 'bg-running animate-pulse',
    copied: 'bg-ok', failed: 'bg-bad', stopped: 'bg-bad', skipped: 'bg-faint'
  };

  $: view = copyView(step, sources, Date.now(), $displayZone);
  $: key = `${run}/${step.name}`;
  $: ({ busy, problem } = $attempts[key] ?? idle);
  $: if (problem && (view.kind === 'copying' || view.kind === 'copied')) note(key, { problem: '' });

  async function copy() {
    if (busy) return;
    const id = key;
    note(id, { busy: true, problem: '' });
    try { await copyNow(run, step.name, fetcher); resolve(`copy-answer:${id}`); }
    catch (caught) {
      notify({ tone: 'error', text: 'The answer could not be copied. Try again or check the Activity page.', detail: actionErrorDetail(caught), key: `copy-answer:${id}` });
    }
    // Also after a refusal: it usually means that the state on screen is old.
    try { await onchanged(); } finally { note(id, { busy: false }); }
  }
</script>

<div class="min-w-0">
  <div class="flex flex-wrap items-center gap-x-2">
    <span class="st" class:whitespace-normal={brief}><i class={`dot ${dots[view.kind]}`} aria-hidden="true"></i>{view.text}</span>
    {#if view.canCopy}<button type="button" class="link relative z-10 inline-flex items-center text-sm font-medium disabled:cursor-not-allowed disabled:opacity-50 max-tab:min-h-11 max-tab:min-w-11" aria-label={`Copy the answer of ${step.name} now`} disabled={busy} on:click={copy}>{busy ? 'Asking…' : 'Copy now'}</button>{/if}
  </div>
  {#if view.detail && !brief}<p class="max-w-[60ch] break-words text-xs text-faint">{view.detail}</p>{/if}
</div>
