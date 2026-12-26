import { render, screen } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import WeekdayPicker from './WeekdayPicker.svelte';
import source from './WeekdayPicker.svelte?raw';

const names = ['Sunday', 'Monday', 'Tuesday', 'Wednesday', 'Thursday', 'Friday', 'Saturday'];

function mount(value: unknown, props: { disabled?: boolean; key?: string; summary?: boolean; none?: string } = {}) {
  const onchange = vi.fn();
  const view = render(WeekdayPicker, { id: 'days', labelledby: 'days-label', value, onchange, ...props });
  return { onchange, ...view };
}

describe('WeekdayPicker', () => {
  it('shows seven round chips, Sunday first, with full names as labels and tooltips', () => {
    mount(['Sunday']);
    const chips = names.map((name) => screen.getByRole('button', { name }));
    expect(chips.map((chip) => chip.textContent)).toEqual(['S', 'M', 'T', 'W', 'T', 'F', 'S']);
    expect(chips.map((chip) => chip.getAttribute('title'))).toEqual(names);
    expect(chips.every((chip) => chip.classList.contains('rounded-full'))).toBe(true);
    expect(chips.map((chip) => chip.getAttribute('aria-pressed'))).toEqual(['true', 'false', 'false', 'false', 'false', 'false', 'false']);
  });

  it('gives a finger 44 px on a phone for the quick choices, in Simple and in every row of Advanced', () => {
    mount([]);
    for (const name of ['Every day', 'Sun-Thu', 'Weekdays', 'Weekend']) expect(screen.getByRole('button', { name })).toHaveClass('max-tab:min-h-11');
  });

  it('keeps the chips small with a mouse and larger under a finger, and does not stretch them', () => {
    mount([]);
    expect(document.querySelector('.days')).not.toBeNull();
    expect(source).toMatch(/--chip: 36px/);
    expect(source).toMatch(/@media \(pointer: coarse\) \{ \.days \{ --chip: 44px; \} \}/);
    expect(source).toMatch(/max-width: calc\(7 \* var\(--chip\)/);
  });

  it('saves a toggle as full names in calendar order', async () => {
    const user = userEvent.setup();
    const { onchange } = mount(['Monday', 'Sunday']);
    await user.click(screen.getByRole('button', { name: 'Saturday' }));
    expect(onchange).toHaveBeenLastCalledWith(['Sunday', 'Monday', 'Saturday']);
    await user.click(screen.getByRole('button', { name: 'Sunday' }));
    expect(onchange).toHaveBeenLastCalledWith(['Monday']);
  });

  it('toggles with Space and Enter and moves between chips with the arrow keys', async () => {
    const user = userEvent.setup();
    const { onchange } = mount([]);
    await user.tab();
    expect(screen.getByRole('button', { name: 'Sunday' })).toHaveFocus();
    await user.keyboard('{ArrowRight}');
    expect(screen.getByRole('button', { name: 'Monday' })).toHaveFocus();
    await user.keyboard(' ');
    expect(onchange).toHaveBeenLastCalledWith(['Monday']);
    await user.keyboard('{End}');
    expect(screen.getByRole('button', { name: 'Saturday' })).toHaveFocus();
    await user.keyboard('{Enter}');
    expect(onchange).toHaveBeenLastCalledWith(['Saturday']);
    await user.keyboard('{ArrowRight}');
    expect(screen.getByRole('button', { name: 'Saturday' })).toHaveFocus();
    await user.keyboard('{Home}{ArrowLeft}');
    expect(screen.getByRole('button', { name: 'Sunday' })).toHaveFocus();
  });

  it('fills the days with the quick choices and marks the one that matches', async () => {
    const user = userEvent.setup();
    const { onchange } = mount(['Sunday', 'Monday', 'Tuesday', 'Wednesday', 'Thursday']);
    expect(screen.getByRole('button', { name: 'Sun-Thu' })).toHaveAttribute('aria-pressed', 'true');
    expect(screen.getByRole('button', { name: 'Weekdays' })).toHaveAttribute('aria-pressed', 'false');
    await user.click(screen.getByRole('button', { name: 'Every day' }));
    expect(onchange).toHaveBeenLastCalledWith(names);
    await user.click(screen.getByRole('button', { name: 'Weekdays' }));
    expect(onchange).toHaveBeenLastCalledWith(['Monday', 'Tuesday', 'Wednesday', 'Thursday', 'Friday']);
    await user.click(screen.getByRole('button', { name: 'Weekend' }));
    expect(onchange).toHaveBeenLastCalledWith(['Sunday', 'Saturday']);
    await user.click(screen.getByRole('button', { name: 'Sun-Thu' }));
    expect(onchange).toHaveBeenLastCalledWith(['Sunday', 'Monday', 'Tuesday', 'Wednesday', 'Thursday']);
  });

  it('reads the summary and warns when no day is picked', async () => {
    const view = mount(['Sunday', 'Monday', 'Tuesday', 'Wednesday', 'Thursday']);
    expect(document.querySelector('[data-summary]')).toHaveTextContent('Sun-Thu');
    expect(document.querySelector('[data-none]')).toBeNull();
    await view.rerender({ value: [...names] });
    expect(document.querySelector('[data-summary]')).toHaveTextContent('Every day');
    await view.rerender({ value: [] });
    expect(document.querySelector('[data-summary]')).toHaveTextContent('Never: no working hours');
    expect(document.querySelector('[data-none]')).toHaveTextContent('Without a weekday there are no working hours');
  });

  it('is the field of schedule.days with its summary and its warning unless a row of hours says otherwise', async () => {
    const view = mount([]);
    expect(document.getElementById('days')).toHaveAttribute('data-key', 'schedule.days');
    view.unmount();
    mount([], { key: 'schedule.windows.1.days', summary: false, none: 'Pick at least one day.' });
    expect(document.getElementById('days')).toHaveAttribute('data-key', 'schedule.windows.1.days');
    expect(document.querySelector('[data-summary]')).toBeNull();
    expect(document.querySelector('[data-none]')).toHaveTextContent(/^Pick at least one day\.$/);
  });

  it('is read-only when it is locked', async () => {
    const user = userEvent.setup();
    const { onchange } = mount(['Monday'], { disabled: true });
    await user.click(screen.getByRole('button', { name: 'Tuesday' }));
    await user.click(screen.getByRole('button', { name: 'Every day' }));
    expect(onchange).not.toHaveBeenCalled();
    expect(screen.getByRole('button', { name: 'Tuesday' })).toHaveAttribute('aria-disabled', 'true');
    expect(screen.getByRole('button', { name: 'Monday' })).toHaveAttribute('aria-pressed', 'true');
  });

  it('keeps a saved entry that is not a weekday, says so, and lets a quick choice drop it', async () => {
    const user = userEvent.setup();
    const { onchange } = mount(['monday', 'Sunday']);
    expect(document.querySelector('[data-others]')).toHaveTextContent('Not a weekday: monday');
    await user.click(screen.getByRole('button', { name: 'Tuesday' }));
    expect(onchange).toHaveBeenLastCalledWith(['Sunday', 'Tuesday', 'monday']);
    await user.click(screen.getByRole('button', { name: 'Weekdays' }));
    expect(onchange).toHaveBeenLastCalledWith(['Monday', 'Tuesday', 'Wednesday', 'Thursday', 'Friday']);
  });
});
