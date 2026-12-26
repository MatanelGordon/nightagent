import { fireEvent, render, screen } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import ClockField from './ClockField.svelte';

function mount(value: string, props: Record<string, unknown> = {}) {
  const oninput = vi.fn();
  const view = render(ClockField, { id: 'stop', key: 'schedule.stop_after', label: 'Stop after', value, start: '17:00', optional: true, emptyNote: 'No stop time is set.', oninput, ...props });
  return { oninput, ...view };
}
const marker = () => document.querySelector('[data-next-day]');
const note = () => document.querySelector('[data-note]');
const field = () => document.getElementById('stop') as HTMLInputElement;

describe('ClockField', () => {
  it('is a 24-hour time input that takes whole minutes', () => {
    mount('07:30');
    expect(field()).toHaveAttribute('type', 'time');
    expect(field()).toHaveAttribute('step', '60');
    expect(field()).toHaveValue('07:30');
  });

  it('shows +1 and the next day when the stop is earlier than the start', () => {
    mount('07:30');
    expect(marker()).toHaveTextContent('+1');
    expect(marker()).toHaveAttribute('title', 'The next day');
    expect(note()).toHaveTextContent('Stops the next day at 07:30 · Working hours last 14h 30m');
    expect(field()).toHaveAccessibleDescription(/next day/);
  });

  it('shows no +1 on the same day', () => {
    mount('12:00', { start: '10:00' });
    expect(marker()).toBeNull();
    expect(note()).toHaveTextContent('Stops the same day at 12:00 · Working hours last 2h');
  });

  it('warns without +1 when stop and start are the same minute', () => {
    mount('10:00', { start: '10:00' });
    expect(marker()).toBeNull();
    expect(note()).toHaveTextContent('Same minute as Start, so working hours last 24 hours');
    expect(note()).toHaveClass('text-warn');
  });

  it('follows both times live', async () => {
    const view = mount('07:30');
    await view.rerender({ start: '06:00' });
    expect(marker()).toBeNull();
    expect(note()).toHaveTextContent('Stops the same day at 07:30 · Working hours last 1h 30m');
    await view.rerender({ value: '05:00' });
    expect(marker()).toHaveTextContent('+1');
    expect(note()).toHaveTextContent('Working hours last 23h');
  });

  it('shows a one-digit hour from the file as a whole time and still says +1', () => {
    mount('7:30');
    expect(field()).toHaveValue('07:30');
    expect(marker()).toHaveTextContent('+1');
  });

  it('passes what the picker gives on as HH:MM, also when a browser adds seconds', async () => {
    const { oninput } = mount('07:30');
    await fireEvent.input(field(), { target: { value: '08:15' } });
    expect(oninput).toHaveBeenLastCalledWith('08:15');
  });

  it('may be empty: it says what that means and has no +1', () => {
    mount('');
    expect(marker()).toBeNull();
    expect(note()).toHaveTextContent('No stop time is set.');
    expect(screen.queryByRole('button', { name: 'Clear Stop after' })).toBeNull();
  });

  it('clears with a button', async () => {
    const user = userEvent.setup();
    const { oninput } = mount('07:30');
    await user.click(screen.getByRole('button', { name: 'Clear Stop after' }));
    expect(oninput).toHaveBeenLastCalledWith('');
  });

  it('does not allow an empty time when it is required, and has no Clear', () => {
    mount('', { optional: false, start: undefined, key: 'schedule.start', label: 'Start' });
    expect(note()).toHaveTextContent('Pick a time.');
    expect(screen.queryByRole('button', { name: /Clear/ })).toBeNull();
  });

  it('says so when the saved text is not a time, and has no +1', () => {
    mount('25:00');
    expect(marker()).toBeNull();
    expect(note()).toHaveTextContent('“25:00” is not a time on the 24-hour clock. Pick a time or clear it.');
  });

  it('has nothing to say beside Start itself', () => {
    mount('17:00', { optional: false, start: undefined, key: 'schedule.start', label: 'Start' });
    expect(marker()).toBeNull();
    expect(note()).toBeNull();
  });

  it('is read-only when locked, with no Clear', async () => {
    const user = userEvent.setup();
    const { oninput } = mount('07:30', { locked: true });
    expect(field()).toHaveAttribute('readonly');
    expect(screen.queryByRole('button', { name: 'Clear Stop after' })).toBeNull();
    expect(marker()).toHaveTextContent('+1');
    await user.click(field());
    expect(oninput).not.toHaveBeenCalled();
  });

  it('names the cutoff without a length', () => {
    mount('06:00', { verb: 'Gives up', length: false, key: 'budget.cutoff', label: 'Cutoff' });
    expect(note()).toHaveTextContent(/^\s*Gives up the next day at 06:00\s*$/);
    expect(marker()).toHaveTextContent('+1');
  });
});
