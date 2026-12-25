<script lang="ts">
  import { badge, facts, type FolderText } from './folder-utils';
  import FolderEditor from './FolderEditor.svelte';
  import type { FolderReport } from './types';

  export let folder: FolderText;
  export let report: FolderReport;
  export let value: string;
  export let saved: string;
  export let data: string;
  export let open = false;
  export let checking = false;
  // Why the folder cannot be changed here, or ''.
  export let fixed = '';
  export let onlyInside = '';
  export let problem = '';
  export let ontoggle: () => void;
  export let onvalue: (value: string) => void;
  export let onbrowse: () => void;
  export let oncreate: () => void;

  $: status = badge(report);
  $: detail = facts(report);
  $: editable = !fixed && !report.environment;
</script>

<div class="flex min-h-8 items-center gap-2">
  <h3 id={`folder-name-${folder.key}`} class={`min-w-0 flex-1 font-semibold ${folder.key === 'share' ? 'text-[15px]' : 'text-[14px]'}`}>{folder.name}</h3>
  <span class="st"><i class={`dot ${checking ? 'bg-faint' : status.tone}`}></i>{checking ? 'Checking…' : status.label}</span>
  {#if editable}<button type="button" class="btn" aria-expanded={open} aria-label={`${open ? 'Done with' : 'Change'} ${folder.name}`} on:click={ontoggle}>{open ? 'Done' : 'Change'}</button>{/if}
</div>
<p class="text-[13px] [overflow-wrap:anywhere]"><span class="font-mono">{report.path || 'No folder'}</span>{#if detail}{' '}<span class="text-faint">· {detail}</span>{/if}</p>
<p class="mt-1.5 text-[13px] text-muted">{folder.job}{#if folder.example}{' '}Example: <span class="inline-block max-w-full break-words font-mono text-[12.5px] text-fg">{folder.example}</span>{/if}</p>
{#if folder.who}<p class="help mt-1">{folder.who} {folder.does}</p>{/if}
{#if fixed}<p class="help mt-1">{fixed}</p>{/if}
{#if report.environment}<p class="help mt-1">Set by <span class="font-mono">{report.environment}</span>. Change it where NightAgent’s environment is set.</p>{/if}
{#if report.in_use && value === saved}<p class="mt-1 break-words text-[12px] text-warn">Until the restart, NightAgent uses <span class="font-mono [overflow-wrap:anywhere]">{report.in_use}</span>.</p>{/if}
{#if open && editable}<FolderEditor {folder} {value} {saved} {data} {onlyInside} path={report.path} {onvalue} {onbrowse} />{/if}
{#each report.issues as issue}<p class={`mt-2 break-words text-[12px] ${issue.level === 'error' ? 'text-bad' : 'text-warn'}`}>{issue.text}</p>{/each}
{#if problem}<p class="mt-2 break-words text-[12px] text-bad" role="alert">{problem}</p>{/if}
{#if report.can_create}<div class="mt-2 flex flex-wrap items-center gap-2"><button type="button" class="btn" aria-label={`Create ${report.path}`} disabled={checking} on:click={oncreate}>Create it</button>{#if value !== saved}<span class="help">Or Save creates it.</span>{/if}</div>{/if}
