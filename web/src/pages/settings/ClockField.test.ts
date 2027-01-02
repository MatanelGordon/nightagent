import { fireEvent, render } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import ClockField from './ClockField.svelte';

// mount shows the field over a value that takes what the field says, as a form does.
function mount(value: string, props: Record<string, unknown> = {}) {
  const oninput = vi.fn((text: string) => void view.rerender({ value: text }));
  const view = render(ClockField, { id: 'end', key: 'schedule.stop_after', label: 'End', value, optional: true, oninput, ...props });
  return { oninput, ...view };
}
const note = () => document.querySelector('[data-note]');
const field = () => document.getElementById('end') as HTMLInputElement;
const type = (text: string) => fireEvent.input(field(), { target: { value: text } });

describe('ClockField', () => {
  it('is a text field on the 24-hour clock, with the number keys on a phone', () => {
    mount('07:30');
    expect(field()).toHaveAttribute('type', 'text');
    expect(field()).toHaveAttribute('inputmode', 'numeric');
    expect(field()).toHaveAttribute('data-key', 'schedule.stop_after');
    expect(field()).toHaveAccessibleName('End');
    expect(field()).toHaveValue('07:30');
    expect(note()).toBeNull();
  });

  it('shows a one-digit hour from the file as a whole time', () => {
    mount('7:30');
    expect(field()).toHaveValue('07:30');
  });

  it.each([['1830', '18:30'], ['18.30', '18:30'], ['7', '07:00'], ['6:30 pm', '18:30']])('takes %s and settles to %s when the field is left', async (typed, time) => {
    const { oninput } = mount('07:30');
    await type(typed);
    expect(oninput).toHaveBeenLastCalledWith(time);
    // The text stays as it was typed until the field is left.
    expect(field()).toHaveValue(typed);
    await fireEvent.blur(field());
    expect(field()).toHaveValue(time);
    expect(note()).toBeNull();
  });

  it('settles on Enter too', async () => {
    mount('07:30');
    await type('2215');
    await fireEvent.keyDown(field(), { key: 'Enter' });
    expect(field()).toHaveValue('22:15');
  });

  it('keeps what is not a time, says so once the field is left, and passes it on as it is', async () => {
    const { oninput } = mount('07:30');
    await type('25:00');
    expect(oninput).toHaveBeenLastCalledWith('25:00');
    expect(note()).toBeNull();
    await fireEvent.blur(field());
    expect(field()).toHaveValue('25:00');
    expect(field()).toHaveAttribute('aria-invalid', 'true');
    expect(note()).toHaveTextContent(/^“25:00” is not a time\. Write it like 18:30\.$/);
    expect(field()).toHaveAccessibleDescription('“25:00” is not a time. Write it like 18:30.');
    await type('05:00');
    await fireEvent.blur(field());
    expect(note()).toBeNull();
    expect(field()).not.toHaveAttribute('aria-invalid');
  });

  it('keeps what is not a time when the form answers with another value, until one comes from elsewhere', async () => {
    const oninput = vi.fn((_: string) => void view.rerender({ value: '' }));
    const view = render(ClockField, { id: 'end', key: 'k', label: 'End', value: '07:30', oninput });
    await type('7:99');
    await fireEvent.blur(field());
    expect(field()).toHaveValue('7:99');
    expect(note()).toHaveTextContent('“7:99” is not a time.');
    // Discard, or another line that takes this place.
    await view.rerender({ value: '09:00' });
    expect(field()).toHaveValue('09:00');
    expect(note()).toBeNull();
  });

  it('says so when the saved text is not a time', () => {
    mount('7pm-ish');
    expect(field()).toHaveValue('7pm-ish');
    expect(note()).toHaveTextContent('“7pm-ish” is not a time. Write it like 18:30.');
  });

  it('may be empty where that is allowed, and asks for a time where it is not', async () => {
    const { oninput, unmount } = mount('07:30');
    await type('');
    await fireEvent.blur(field());
    expect(oninput).toHaveBeenLastCalledWith('');
    expect(note()).toBeNull();
    unmount();
    mount('', { optional: false });
    expect(note()).toHaveTextContent(/^Write a time, like 18:30\.$/);
    expect(field()).toHaveAttribute('aria-invalid', 'true');
  });

  it('goes 30 minutes up and down with the arrow keys, also over midnight', async () => {
    const { oninput } = mount('23:45');
    await fireEvent.keyDown(field(), { key: 'ArrowUp' });
    expect(oninput).toHaveBeenLastCalledWith('00:15');
    expect(field()).toHaveValue('00:15');
    await fireEvent.keyDown(field(), { key: 'ArrowDown' });
    await fireEvent.keyDown(field(), { key: 'ArrowDown' });
    expect(oninput).toHaveBeenLastCalledWith('23:15');
  });

  it('selects all of it on focus', async () => {
    mount('07:30');
    await userEvent.setup().tab();
    expect(field()).toHaveFocus();
    expect([field().selectionStart, field().selectionEnd]).toEqual([0, 5]);
  });

  it('is read-only when locked', async () => {
    const { oninput } = mount('07:30', { locked: true });
    expect(field()).toHaveAttribute('readonly');
    await fireEvent.keyDown(field(), { key: 'ArrowUp' });
    expect(oninput).not.toHaveBeenCalled();
  });

  it('shows that Save refused it', () => {
    mount('07:30', { invalid: true });
    expect(field()).toHaveAttribute('aria-invalid', 'true');
  });

  it('leaves its words to the form where it shares a border', async () => {
    mount('07:30', { bare: true, note: 'line-said' });
    await type('99');
    await fireEvent.blur(field());
    expect(note()).toBeNull();
    expect(field()).toHaveAttribute('aria-describedby', 'line-said');
  });
});
