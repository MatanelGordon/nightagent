<script lang="ts">
  // The one card of a step: the Flow node, the List card and the phone card all draw it, so the status, the
  // sentence about what the step waits for and the links Answer, Report and Output log sit in the same place.
  import NodeLabel from './NodeLabel.svelte';
  import PickButton from './PickButton.svelte';
  import Status from '../ui/Status.svelte';
  import Switch from '../ui/Switch.svelte';
  import { requiresWords } from './requires';
  import { laneWait } from './states';
  import { words } from '../words';
  import type { ChainNode } from './types';

  export let node: ChainNode;
  // waits: what the step waits for, in words (see sentences.ts).
  export let waits = '';
  // name: the accessible name of the step's own link where the label alone says too little.
  export let name: string | undefined = undefined;
  // dense: the fixed size of a Flow node; a list card has room and makes the whole card open the step.
  export let dense = false;
  export let selectable = false;
  export let chosen = false;
  export let onopen: (id: string) => void = () => undefined;
  export let onpick: (id: string) => void = () => undefined;
  // ontoggle: the switch "Last run must succeed" was turned. The card shows what the node says, never its own guess.
  export let ontoggle: (id: string, value: boolean) => void = () => undefined;

  // In a pickable graph a step is a pick (selectable true), unavailable (false) or neither (unset, such as the new prompt).
  $: picks = selectable && node.selectable !== undefined;
  // A Flow node with a Pick button has room for its name and one line: where it stands, or else its summary.
  $: tight = dense && picks;
  $: preview = node.answerPreview || node.summary;
  $: links = [
    { href: node.answerHref, text: words.answer },
    { href: node.reportHref, text: words.report },
    { href: node.logHref && node.logHref !== node.href ? node.logHref : undefined, text: words.outputLog }
  ].filter((link) => link.href);
  // On a phone each link is a target of 44 by 44 px; the Flow node is never drawn there.
  // The Flow node is 206 px wide inside: three links and a duration do not fit one line there. So the dense card
  // (data-dense) has two lines: the attempt, the chip and the duration, and under them the links, none of which
  // breaks. The classes are the same in all three cards; only the mark on the card differs.
  // A list card on a phone has no room for the links, the duration and a usage-limit wait on one line: the foot
  // wraps, so the times go under the links, whole.
</script>

<div data-step-card data-dense={dense ? '' : undefined} class="flex min-h-0 min-w-0 flex-1 flex-col">
  <div class="flex items-center justify-between gap-2">
    <NodeLabel {node} {name} {onopen} class={`nodrag nopan min-w-0 truncate font-mono font-semibold max-tab:min-h-11 max-tab:py-3 ${dense ? 'text-xs' : 'after:absolute after:inset-0'}`} />
    {#if !node.standing}<Status live="off" state={node.state} />{/if}
  </div>
  {#if node.standing}<Status live="off" state={node.state} label={node.standing} help={node.standing === laneWait.text ? laneWait.help : ''} whole={!dense} class="mt-1 max-w-full self-start" />{/if}
  {#if !node.standing || (preview && !tight)}<p class={`text-xs ${dense ? 'truncate' : 'line-clamp-2 break-words'} ${node.standing ? 'mt-0.5 leading-4' : 'mt-1'} ${node.state === 'waiting' ? 'font-mono text-warn' : 'text-faint'}`}>{preview || '—'}</p>{/if}
  {#if node.reportState && !tight}<p class="truncate text-xs text-muted">{node.reportState}</p>{/if}
  {#if !node.standing && waits && !tight}<p class={`text-xs text-faint ${dense ? 'truncate' : 'break-words'}`} data-step-waits>{waits}</p>{/if}
  <!-- A list card has room for the setting; the Flow node has not, and there the arrow into it says the same. -->
  {#if !dense && node.canToggle}
    <div data-step-requires class="relative z-10 mt-1 flex items-center gap-2">
      <Switch label={requiresWords.name} checked={!!node.requiresSuccess} onchange={(value) => ontoggle(node.id, value)} />
      <p class="min-w-0 text-xs text-faint"><span class="text-muted">{requiresWords.name}</span>{#if node.requiresSuccess}{' '}<span data-requires-chip title={requiresWords.tooltip} class="whitespace-nowrap rounded-full border border-line-strong px-1.5 text-fg">{requiresWords.badge}</span>{/if}<span class="block">{requiresWords.helper}</span></p>
    </div>
  {:else if !dense && node.requiresSuccess}<p class="text-xs text-faint" data-step-requires>{requiresWords.tooltip}</p>{/if}
  <div data-step-links class="mt-auto flex flex-wrap items-center justify-between gap-x-2 pt-1 font-mono text-xs text-faint">
    <span class="flex min-w-0 items-center gap-2 [[data-dense]_&]:flex-1">{#if node.attempts !== undefined && node.attempts > 1}<span class="[[data-dense]_&]:truncate">{`Attempt ${node.attempts}${node.maxAttempts === undefined ? '' : ` (max ${node.maxAttempts})`}`}</span>{/if}{#if node.chip}<span class="min-w-0 truncate rounded-full border border-line px-1.5 font-sans text-xs text-muted">{node.chip}</span>{/if}</span>
    <span data-step-foot class="flex max-w-full flex-wrap items-center justify-end gap-x-2 [[data-dense]_&]:contents">{#if links.length}<span class="flex items-center gap-2 [[data-dense]_&]:order-1 [[data-dense]_&]:w-full">{#each links as link (link.text)}<a href={link.href} class="link nodrag nopan relative z-10 whitespace-nowrap font-sans max-tab:inline-flex max-tab:min-h-11 max-tab:min-w-11 max-tab:items-center max-tab:justify-center">{link.text}</a>{/each}</span>{/if}<span data-step-times class="text-right [[data-dense]_&]:shrink-0"><span class="whitespace-nowrap">{node.duration ?? ''}</span>{#if node.wait}{' '}<span class="whitespace-nowrap" title="Usage-limit wait">· <span class={dense ? 'sr-only' : ''}>usage-limit wait</span>{' '}{node.wait}</span>{/if}</span></span>
  </div>
  {#if picks}<PickButton {node} {chosen} {onpick} />{/if}
</div>
