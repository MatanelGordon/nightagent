<script lang="ts">
  type Tab = { value: string; label: string; count?: number; disabled?: boolean };

  export let label: string;
  export let tabs: Tab[] = [];
  export let value: string;
  /** The id of the panel that shows the chosen tab, which names itself by `<panel>-<value>`. */
  export let panel: string | undefined = undefined;
  export let onchange: (value: string) => void = () => undefined;

  // With no tab chosen (value names none of them) the first one that works takes the keyboard.
  $: entry = tabs.some((tab) => tab.value === value) ? value : tabs.find((tab) => !tab.disabled)?.value;

  function choose(next: Tab, button?: HTMLButtonElement) {
    if (next.disabled) return;
    onchange(next.value);
    button?.focus();
  }

  function keydown(event: KeyboardEvent, index: number) {
    const enabled = tabs.map((tab, tabIndex) => ({ tab, tabIndex })).filter(({ tab }) => !tab.disabled);
    const current = enabled.findIndex(({ tabIndex }) => tabIndex === index);
    let target = current;
    if (event.key === 'ArrowRight') target = (current + 1) % enabled.length;
    else if (event.key === 'ArrowLeft') target = (current - 1 + enabled.length) % enabled.length;
    else if (event.key === 'Home') target = 0;
    else if (event.key === 'End') target = enabled.length - 1;
    else return;
    if (!enabled.length) return;
    event.preventDefault();
    const next = enabled[target];
    const buttons = (event.currentTarget as HTMLElement).parentElement?.querySelectorAll<HTMLButtonElement>('[role=tab]');
    choose(next.tab, buttons?.[next.tabIndex]);
  }
</script>

<div class="tabs" role="tablist" aria-label={label}>
  {#each tabs as tab, index}
    <button
      type="button"
      class="tab"
      role="tab"
      id={panel && `${panel}-${tab.value}`}
      aria-controls={panel}
      aria-selected={tab.value === value}
      tabindex={tab.value === entry ? 0 : -1}
      disabled={tab.disabled}
      on:click={(event) => choose(tab, event.currentTarget)}
      on:keydown={(event) => keydown(event, index)}
    >{tab.label}{#if tab.count !== undefined}<span class="text-faint">{tab.count}</span>{/if}</button>
  {/each}
</div>
