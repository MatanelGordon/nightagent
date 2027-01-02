<script lang="ts">
  type Segment = { value: string; label: string; disabled?: boolean };

  export let label: string;
  export let options: Segment[] = [];
  export let value: string;
  export let describedby: string | undefined = undefined;
  export let onchange: (value: string) => void = () => undefined;

  function choose(next: Segment, button?: HTMLButtonElement) {
    if (next.disabled) return;
    onchange(next.value);
    button?.focus();
  }

  function keydown(event: KeyboardEvent, index: number) {
    const enabled = options.map((option, optionIndex) => ({ option, optionIndex })).filter(({ option }) => !option.disabled);
    const current = enabled.findIndex(({ optionIndex }) => optionIndex === index);
    let target = current;
    if (event.key === 'ArrowRight' || event.key === 'ArrowDown') target = (current + 1) % enabled.length;
    else if (event.key === 'ArrowLeft' || event.key === 'ArrowUp') target = (current - 1 + enabled.length) % enabled.length;
    else if (event.key === 'Home') target = 0;
    else if (event.key === 'End') target = enabled.length - 1;
    else return;
    event.preventDefault();
    const next = enabled[target];
    const buttons = (event.currentTarget as HTMLElement).parentElement?.querySelectorAll<HTMLButtonElement>('button');
    choose(next.option, buttons?.[next.optionIndex]);
  }
</script>

<div class="seg" role="group" aria-label={label} aria-describedby={describedby}>
  {#each options as option, index}
    <button
      type="button"
      class="seg-item"
      aria-pressed={option.value === value}
      tabindex={option.value === value ? 0 : -1}
      disabled={option.disabled}
      on:click={(event) => choose(option, event.currentTarget)}
      on:keydown={(event) => keydown(event, index)}
    >{option.label}</button>
  {/each}
</div>
