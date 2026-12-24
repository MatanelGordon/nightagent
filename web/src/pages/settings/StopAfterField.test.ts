import { render, screen } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import StopAfterField from './StopAfterField.svelte';

function mount(value: string, start: unknown, props: { locked?: boolean } = {}) {
  const oninput = vi.fn();
  const view = render(StopAfterField, { id: 'stop', value, start, oninput, ...props });
  return { oninput, ...view };
}
const marker = () => document.querySelector('[data-next-day]');
const note = () => document.querySelector('[data-note]');

describe('StopAfterField', () => {
  it('shows +1 and the next day when the stop is earlier than the start', () => {
    mount('07:30', '17:00');
    expect(marker()).toHaveTextContent('+1');
    expect(marker()).toHaveAttribute('title', 'The next day');
    expect(note()).toHaveTextContent('Stops the next day at 07:30 · Runs 14h 30m');
    expect(screen.getByRole('textbox')).toHaveValue('07:30');
    expect(screen.getByRole('textbox')).toHaveAccessibleDescription(/next day/);
  });

  it('shows no +1 on the same day', () => {
    mount('12:00', '10:00');
    expect(marker()).toBeNull();
    expect(note()).toHaveTextContent('Stops the same day at 12:00 · Runs 2h');
  });

  it('warns without +1 when stop and start are the same minute', () => {
    mount('10:00', '10:00');
    expect(marker()).toBeNull();
    expect(note()).toHaveTextContent('Same minute as Start, so the window is empty');
    expect(note()).toHaveClass('text-warn');
  });

  it('follows both fields live', async () => {
    const view = mount('07:30', '17:00');
    await view.rerender({ start: '06:00' });
    expect(marker()).toBeNull();
    expect(note()).toHaveTextContent('Stops the same day at 07:30 · Runs 1h 30m');
    await view.rerender({ value: '05:00' });
    expect(marker()).toHaveTextContent('+1');
    expect(note()).toHaveTextContent('Runs 23h');
    await view.rerender({ value: '0' });
    expect(marker()).toBeNull();
    expect(note()).toHaveTextContent('Use the 24-hour clock, like 07:30.');
  });

  it('passes what is typed on and is read-only when locked', async () => {
    const user = userEvent.setup();
    const { oninput } = mount('07:30', '17:00');
    await user.type(screen.getByRole('textbox'), '1');
    expect(oninput).toHaveBeenLastCalledWith('07:301');
  });

  it('does not take typing when locked', async () => {
    const user = userEvent.setup();
    const { oninput } = mount('07:30', '17:00', { locked: true });
    expect(screen.getByRole('textbox')).toHaveAttribute('readonly');
    await user.type(screen.getByRole('textbox'), '1');
    expect(oninput).not.toHaveBeenCalled();
    expect(marker()).toHaveTextContent('+1');
  });
});
