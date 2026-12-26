import { fireEvent, render, screen } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import type { Weekday } from './schedule-window';
import WeekdayPicker from './WeekdayPicker.svelte';

const names = ['Sunday', 'Monday', 'Tuesday', 'Wednesday', 'Thursday', 'Friday', 'Saturday'];
const day = (name: string) => screen.getByRole('button', { name });

function mount(value: Weekday[], props: { disabled?: boolean; invalid?: boolean; note?: string } = {}) {
  const onpick = vi.fn();
  const view = render(WeekdayPicker, { key: 'schedule.days', value, onpick, ...props });
  return { onpick, ...view };
}

describe('WeekdayPicker', () => {
  it('shows seven square buttons, Sunday first, with full names for a screen reader and as tooltips', () => {
    mount(['Sunday']);
    const buttons = names.map(day);
    expect(buttons.map((button) => button.textContent)).toEqual(['S', 'M', 'T', 'W', 'T', 'F', 'S']);
    expect(buttons.map((button) => button.getAttribute('title'))).toEqual(names);
    expect(buttons.map((button) => button.getAttribute('aria-pressed'))).toEqual(['true', 'false', 'false', 'false', 'false', 'false', 'false']);
    const group = screen.getByRole('group', { name: 'Days' });
    expect(group).toHaveAttribute('data-key', 'schedule.days');
    expect(group).toHaveAttribute('tabindex', '-1');
  });

  it('is 30 px with a mouse, and 44 px high on a phone, and as wide as the line in a narrow form', () => {
    mount([]);
    expect(day('Monday')).toHaveClass('size-[30px]', 'max-tab:h-11', '@max-[520px]:w-auto', '@max-[520px]:flex-1');
    expect(screen.getByRole('group', { name: 'Days' })).toHaveClass('@max-[520px]:w-full');
  });

  it('picks and unpicks one day with one click', async () => {
    const user = userEvent.setup();
    const { onpick } = mount(['Monday']);
    await user.click(day('Saturday'));
    expect(onpick.mock.calls).toEqual([[['Saturday'], true]]);
    await user.click(day('Monday'));
    expect(onpick.mock.calls.slice(1)).toEqual([[['Monday'], false]]);
  });

  it('toggles with Space and Enter and moves between the days with the arrow keys', async () => {
    const user = userEvent.setup();
    const { onpick } = mount(['Monday']);
    day('Monday').focus();
    await user.keyboard(' ');
    expect(onpick).toHaveBeenLastCalledWith(['Monday'], false);
    await user.keyboard('{ArrowRight}');
    expect(day('Tuesday')).toHaveFocus();
    await user.keyboard('{Enter}');
    expect(onpick).toHaveBeenLastCalledWith(['Tuesday'], true);
    await user.keyboard('{ArrowLeft}{ArrowLeft}{ArrowLeft}');
    expect(day('Sunday')).toHaveFocus();
    await user.keyboard('{End}');
    expect(day('Saturday')).toHaveFocus();
    await user.keyboard('{ArrowDown}{Home}{ArrowUp}');
    expect(day('Sunday')).toHaveFocus();
    expect(onpick).toHaveBeenCalledTimes(2);
  });

  it('gives the days that are dragged over the state of the day that was pressed', async () => {
    const { onpick } = mount(['Monday', 'Wednesday']);
    await fireEvent.pointerDown(day('Tuesday'), { button: 0 });
    for (const name of ['Wednesday', 'Thursday', 'Friday']) await fireEvent.pointerOver(day(name));
    await fireEvent.pointerUp(window);
    // Wednesday was picked already.
    expect(onpick.mock.calls).toEqual([[['Tuesday'], true], [['Thursday'], true], [['Friday'], true]]);
    await fireEvent.pointerOver(day('Saturday'));
    expect(onpick).toHaveBeenCalledTimes(3);

    // Both days get the state at once, so that the form hears of them together.
    await fireEvent.pointerDown(day('Monday'), { button: 0 });
    await fireEvent.pointerOver(day('Wednesday'));
    await fireEvent.pointerUp(window);
    expect(onpick.mock.calls.slice(3)).toEqual([[['Monday', 'Wednesday'], false]]);
    await fireEvent.pointerDown(day('Monday'), { button: 0 });
    await fireEvent.pointerOver(day('Sunday'));
    await fireEvent.pointerUp(window);
    expect(onpick.mock.calls.slice(4)).toEqual([[['Monday'], false]]);
  });

  it('changes nothing when a finger that touched a day scrolls the page instead', async () => {
    const { onpick } = mount(['Monday']);
    expect(screen.getByRole('group', { name: 'Days' })).toHaveClass('touch-pan-y');
    await fireEvent.pointerDown(day('Tuesday'), { button: 0 });
    await fireEvent.pointerCancel(window);
    await fireEvent.pointerOver(day('Wednesday'));
    await fireEvent.pointerUp(window);
    expect(onpick).not.toHaveBeenCalled();
  });

  it('is read-only when it is locked', async () => {
    const user = userEvent.setup();
    const { onpick } = mount(['Monday'], { disabled: true });
    await user.click(day('Tuesday'));
    await fireEvent.click(day('Tuesday'));
    expect(onpick).not.toHaveBeenCalled();
    expect(day('Tuesday')).toHaveAttribute('aria-disabled', 'true');
    expect(day('Monday')).toHaveAttribute('aria-pressed', 'true');
  });

  it('shows that Save refused the days, with the words that say why', () => {
    mount([], { invalid: true, note: 'said' });
    const group = screen.getByRole('group', { name: 'Days' });
    expect(group).toHaveAttribute('aria-invalid', 'true');
    expect(group).toHaveAttribute('aria-describedby', 'said');
  });
});
