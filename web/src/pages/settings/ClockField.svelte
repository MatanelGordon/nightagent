<script lang="ts">
  // A time of day as text on the 24-hour clock. The time input of a browser shows AM/PM and a clock where the
  // rest of the app writes 18:30.
  import { tick } from 'svelte';
  import { clockText, minutesOf, timeOf } from './schedule-window';

  export let id: string;
  export let key: string;
  /** The name for a screen reader, where no label stands beside the field. */
  export let label: string | undefined = undefined;
  export let value: string;
  export let locked = false;
  /** Whether an empty time is allowed, as for End and the cutoff. */
  export let optional = false;
  /** Save refused the time. */
  export let invalid = false;
  /** Inside one border with another time: the field has none, and the form shows `problem` where `note` says. */
  export let bare = false;
  export let note = `${id}-note`;
  /** What is wrong with the text, '' for a time. A form reads it with bind:problem. */
  export let problem = '';
  export let onfocus: () => void = () => undefined;
  /** Gets the time as HH:MM, or the text as it is when it is not a time. */
  export let oninput: (text: string) => void = () => undefined;

  // typed is the text as somebody wrote it: while they write, and afterwards for as long as it is not a time.
  let typed: string | null = null;
  let writing = false, ours = false;
  // A value from elsewhere, as after Discard, replaces what was typed.
  $: fresh(value);
  function fresh(_: string) { if (!ours) typed = null; }
  $: text = typed ?? timeOf(value) ?? value;
  $: problem = writing ? '' : text.trim() === '' ? (optional ? '' : 'Write a time, like 18:30.') : timeOf(text) === null ? `“${text.trim()}” is not a time. Write it like 18:30.` : '';

  async function say(next: string) {
    typed = next;
    ours = true;
    oninput(timeOf(next) ?? next.trim());
    await tick();
    ours = false;
  }
  function settle() {
    writing = false;
    if (typed !== null && (timeOf(typed) !== null || optional && typed.trim() === '')) typed = null;
  }
  function keys(event: KeyboardEvent) {
    if (event.key === 'Enter') return settle();
    const step = ({ ArrowUp: 30, ArrowDown: -30 } as Record<string, number>)[event.key];
    if (!step) return;
    event.preventDefault();
    if (!locked) void say(clockText(((minutesOf(timeOf(text)) ?? 0) + step + 1440) % 1440));
  }
</script>

<input {id} data-key={key} aria-label={label} type="text" inputmode="numeric" autocomplete="off" spellcheck="false" maxlength="11" value={text}
  class={bare ? 'h-6 w-[58px] rounded-[4px] bg-transparent text-center font-mono text-[13px] text-fg focus:bg-ink-700 focus:outline-none read-only:text-muted aria-invalid:text-bad max-tab:h-9 max-tab:w-[60px]' : 'input mt-1 w-[88px] font-mono'}
  readonly={locked} aria-readonly={locked} aria-invalid={invalid || problem ? 'true' : undefined} aria-describedby={invalid || problem ? note : undefined}
  on:focus={(event) => { event.currentTarget.select(); onfocus(); }} on:input={(event) => { writing = true; void say(event.currentTarget.value); }} on:blur={settle} on:keydown={keys}>
{#if problem && !bare}<p id={note} class="mt-1 break-words text-[12px] text-bad" data-note>{problem}</p>{/if}
