import { fireEvent, render, screen, within } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import HoursForm from './HoursForm.svelte';

const sunToThu = ['Sunday', 'Monday', 'Tuesday', 'Wednesday', 'Thursday'];
const simple = { days: sunToThu, start: '17:00', stop_after: '07:30', windows: [] as string[] };
const owner = ['Sun-Thu 18:30-07:30', 'Fri-Sat 00:00-23:00'];
const advanced = { ...simple, windows: owner };

// mount shows the form over a schedule that takes what the form sets, as the Settings page does.
function mount(schedule: Record<string, unknown>, props: { locked?: boolean; error?: string } = {}) {
  const state = { schedule };
  const onset = vi.fn((key: string, value: unknown) => {
    state.schedule = { ...state.schedule, [key.split('.')[1]]: value };
    void view.rerender({ schedule: state.schedule });
  });
  const view = render(HoursForm, { schedule, onset, ...props });
  return { onset, state, view };
}

const choice = (name: string) => within(screen.getByRole('group', { name: 'Hours' })).getByRole('button', { name });
const row = (number: number) => screen.getByRole('group', { name: `Hours ${number}` });
const day = (number: number, name: string) => within(row(number)).getByRole('button', { name });
const pressed = (number: number) => within(row(number)).queryAllByRole('button', { pressed: true }).map((item) => item.getAttribute('data-day')).filter(Boolean);
const time = (number: number, name: string) => within(row(number)).getByLabelText(name);
const setTime = (number: number, name: string, value: string) => fireEvent.input(time(number, name), { target: { value } });
const words = () => document.querySelector('[data-hours-words]');
const note = () => document.querySelector('[data-form-note]');
const dialog = () => screen.getByRole('alertdialog', { name: 'Switch to Simple?' });
const lastWindows = (onset: ReturnType<typeof mount>['onset']) => onset.mock.calls.filter(([key]) => key === 'schedule.windows').at(-1)?.[1];

describe('HoursForm', () => {
  it('opens on Simple while there are no rows, and shows nothing of Advanced', () => {
    mount(simple);
    expect(choice('Simple')).toHaveAttribute('aria-pressed', 'true');
    expect(choice('Advanced')).toHaveAttribute('aria-pressed', 'false');
    expect(note()).toHaveTextContent(/^Simple: the same hours on every chosen day\.$/);
    expect(screen.queryByRole('group', { name: 'Hours 1' })).toBeNull();
    expect(words()).toBeNull();
    expect(screen.queryByRole('img')).toBeNull();
    const root = document.querySelector('[data-key="schedule.windows"]');
    expect(root).toHaveAttribute('tabindex', '-1');
    expect(root).toHaveAccessibleName('Hours');
    expect(root).toContainElement(choice('Simple'));
  });

  it('opens on Advanced while there are rows, with the rows, their words and the picture of the week', () => {
    mount(advanced);
    expect(choice('Advanced')).toHaveAttribute('aria-pressed', 'true');
    expect(choice('Simple')).toHaveAttribute('aria-pressed', 'false');
    expect(note()).toHaveTextContent(/^Advanced: different hours on different days\.$/);
    expect(pressed(1)).toEqual(sunToThu);
    expect(time(1, 'Start')).toHaveValue('18:30');
    expect(time(1, 'Stop after')).toHaveValue('07:30');
    expect(within(row(1)).getByText('Stops the next day at 07:30 · Working hours last 13h')).toBeVisible();
    expect(row(1).querySelector('[data-next-day]')).not.toBeNull();
    expect(pressed(2)).toEqual(['Friday', 'Saturday']);
    expect(time(2, 'Start')).toHaveValue('00:00');
    expect(time(2, 'Stop after')).toHaveValue('23:00');
    expect(row(2).querySelector('[data-next-day]')).toBeNull();
    expect(within(row(1)).getByText('Runs on')).toBeVisible();
    expect(row(1).querySelector('[data-summary]')).toBeNull();
    expect(row(1)).toHaveAttribute('data-row', '0');
    expect(row(2)).toHaveAttribute('data-row', '1');
    expect(words()).toHaveTextContent(/^Sun–Thu 18:30–07:30, Fri–Sat 00:00–23:00$/);
    expect(words()).toHaveAttribute('aria-live', 'polite');
    const picture = screen.getByRole('img', { name: /^Open: Sun 18:30 to Mon 07:30; .* Thu 18:30 to Fri 23:00; Sat 00:00 to 23:00\.$/ });
    expect(picture).toHaveAttribute('data-week');
    expect(picture).not.toHaveAttribute('tabindex');
    expect([...picture.querySelectorAll('[data-line]')].map((line) => `${line.getAttribute('data-line')} ${line.querySelectorAll('[data-open]').length}`))
      .toEqual(['Sun 1', 'Mon 2', 'Tue 2', 'Wed 2', 'Thu 2', 'Fri 1', 'Sat 1']);
    expect(picture.querySelector('[data-line="Fri"] [data-open]')).toHaveStyle({ left: '0%' });
    expect(picture.querySelector('[data-axis]')).toHaveTextContent(/^00\s*06\s*12\s*18\s*24$/);
  });

  it('starts Advanced from what Simple says, and Simple takes that row back without a question', async () => {
    const user = userEvent.setup();
    const { onset } = mount(simple);
    await user.click(choice('Advanced'));
    expect(onset.mock.calls).toEqual([['schedule.windows', ['Sun-Thu 17:00-07:30']]]);
    expect(choice('Advanced')).toHaveAttribute('aria-pressed', 'true');
    expect(pressed(1)).toEqual(sunToThu);
    expect(time(1, 'Start')).toHaveValue('17:00');
    expect(time(1, 'Stop after')).toHaveValue('07:30');
    await user.click(choice('Advanced'));
    expect(onset).toHaveBeenCalledTimes(1);
    await user.click(choice('Simple'));
    expect(onset.mock.calls.slice(1)).toEqual([['schedule.windows', []]]);
    expect(screen.queryByRole('alertdialog')).toBeNull();
    expect(choice('Simple')).toHaveAttribute('aria-pressed', 'true');
  });

  it('starts Advanced with 24 hours when Simple has no stop time', async () => {
    const { onset } = mount({ ...simple, stop_after: '' });
    await userEvent.setup().click(choice('Advanced'));
    expect(onset.mock.calls).toEqual([['schedule.windows', ['Sun-Thu 17:00-17:00']]]);
    expect(words()).toHaveTextContent(/^Sun–Thu 24 hours from 17:00$/);
  });

  it('sends every row in the exact form when one is edited', async () => {
    const user = userEvent.setup();
    const { onset } = mount(advanced);
    await user.click(day(1, 'Friday'));
    expect(onset).toHaveBeenLastCalledWith('schedule.windows', ['Sun-Fri 18:30-07:30', 'Fri-Sat 00:00-23:00']);
    await user.click(within(row(2)).getByRole('button', { name: 'Every day' }));
    expect(onset).toHaveBeenLastCalledWith('schedule.windows', ['Sun-Fri 18:30-07:30', 'Every day 00:00-23:00']);
    await user.click(within(row(2)).getByRole('button', { name: 'Weekend' }));
    await setTime(2, 'Start', '09:05');
    expect(onset).toHaveBeenLastCalledWith('schedule.windows', ['Sun-Fri 18:30-07:30', 'Sat-Sun 09:05-23:00']);
    await setTime(1, 'Stop after', '18:30');
    expect(onset).toHaveBeenLastCalledWith('schedule.windows', ['Sun-Fri 18:30-18:30', 'Sat-Sun 09:05-23:00']);
    expect(words()).toHaveTextContent(/^Sun–Fri 24 hours from 18:30, Sat–Sun 09:05–23:00$/);
    expect(screen.getByRole('img')).toHaveAccessibleName('Open: Sun 09:05 to Sat 23:00.');
  });

  it('keeps a row that is not finished, says what it lacks, and leaves it out of the words and the picture', async () => {
    const user = userEvent.setup();
    const { onset } = mount(advanced);
    await user.click(day(2, 'Friday'));
    await user.click(day(2, 'Saturday'));
    expect(onset).toHaveBeenLastCalledWith('schedule.windows', ['Sun-Thu 18:30-07:30', ' 00:00-23:00']);
    expect(pressed(2)).toEqual([]);
    expect(row(2).querySelector('[data-none]')).toHaveTextContent(/^Pick at least one day\.$/);
    expect(time(2, 'Start')).toHaveValue('00:00');
    await setTime(1, 'Start', '');
    expect(onset).toHaveBeenLastCalledWith('schedule.windows', ['Sun-Thu -07:30', ' 00:00-23:00']);
    expect(within(row(1)).getByText('Pick a time.')).toBeVisible();
    expect(pressed(1)).toEqual(sunToThu);
    expect(words()).toHaveTextContent(/^$/);
    expect(screen.getByRole('img')).toHaveAccessibleName('Never open.');
  });

  it('adds a row for the days no row has, with the times of the last one, and puts the focus on it', async () => {
    const user = userEvent.setup();
    const { onset } = mount({ ...simple, windows: ['Sun-Thu 18:30-07:30'] });
    const add = screen.getByRole('button', { name: 'Add hours' });
    expect(add).toHaveAttribute('data-add-hours');
    await user.click(add);
    expect(onset.mock.calls).toEqual([['schedule.windows', ['Sun-Thu 18:30-07:30', 'Fri-Sat 18:30-07:30']]]);
    expect(pressed(2)).toEqual(['Friday', 'Saturday']);
    expect(row(2)).toHaveFocus();
    await user.click(screen.getByRole('button', { name: 'Add hours' }));
    expect(lastWindows(onset)).toEqual(['Sun-Thu 18:30-07:30', 'Fri-Sat 18:30-07:30', ' 18:30-07:30']);
    expect(row(3)).toHaveFocus();
    expect(row(3).querySelector('[data-none]')).toHaveTextContent('Pick at least one day.');
  });

  it('removes a row and puts the focus on Add hours; the last row cannot be removed', async () => {
    const user = userEvent.setup();
    const { onset } = mount(advanced);
    expect(within(row(2)).getByRole('button', { name: 'Remove hours 2' })).toHaveTextContent(/^Remove$/);
    await user.click(within(row(1)).getByRole('button', { name: 'Remove hours 1' }));
    expect(onset.mock.calls).toEqual([['schedule.windows', ['Fri-Sat 00:00-23:00']]]);
    expect(pressed(1)).toEqual(['Friday', 'Saturday']);
    expect(screen.queryByRole('group', { name: 'Hours 2' })).toBeNull();
    expect(screen.getByRole('button', { name: 'Add hours' })).toHaveFocus();
    expect(screen.queryByRole('button', { name: /^Remove hours/ })).toBeNull();
  });

  it('takes 14 rows at most and says so', async () => {
    const thirteen = Array.from({ length: 13 }, (_, index) => `Mon ${String(index).padStart(2, '0')}:00-${String(index).padStart(2, '0')}:30`);
    const { onset } = mount({ ...simple, windows: thirteen });
    const add = () => screen.getByRole('button', { name: 'Add hours' });
    expect(add()).toBeEnabled();
    expect(screen.queryByText('14 is the most.')).toBeNull();
    await userEvent.setup().click(add());
    expect(lastWindows(onset)).toHaveLength(14);
    expect(add()).toBeDisabled();
    expect(screen.getByText('14 is the most.')).toBeVisible();
    expect(row(14)).toHaveFocus();
  });

  it('sets the keys of Simple from the one row, in the order days, start, stop, and then drops the rows', async () => {
    const { onset } = mount({ ...simple, windows: ['Fri-Sat 00:00-23:00'] });
    await userEvent.setup().click(choice('Simple'));
    expect(onset.mock.calls).toEqual([
      ['schedule.days', ['Friday', 'Saturday']], ['schedule.start', '00:00'], ['schedule.stop_after', '23:00'], ['schedule.windows', []]
    ]);
    expect(screen.queryByRole('alertdialog')).toBeNull();
    expect(choice('Simple')).toHaveAttribute('aria-pressed', 'true');
  });

  it('asks which hours Simple keeps when there are several rows, and names what goes', async () => {
    const user = userEvent.setup();
    const { onset } = mount(advanced);
    await user.click(choice('Simple'));
    expect(within(dialog()).getByText('Simple has the same hours on every chosen day. Choose the hours it keeps.')).toBeVisible();
    const keep = within(dialog()).getByRole('radiogroup', { name: 'Hours to keep' });
    const first = within(keep).getByRole('radio', { name: 'Sun–Thu 18:30–07:30' });
    const second = within(keep).getByRole('radio', { name: 'Fri–Sat 00:00–23:00' });
    expect(within(keep).getAllByRole('radio')).toEqual([first, second]);
    expect(first).toBeChecked();
    const lost = dialog().querySelector('[data-lost]');
    expect(lost).toHaveTextContent(/^Removed when you save: Fri–Sat 00:00–23:00\.$/);
    expect(lost).toHaveAttribute('aria-live', 'polite');
    expect(within(dialog()).getByRole('button', { name: 'Stay in Advanced' })).toHaveFocus();
    await user.click(second);
    expect(second).toBeChecked();
    expect(first).not.toBeChecked();
    expect(lost).toHaveTextContent(/^Removed when you save: Sun–Thu 18:30–07:30\.$/);
    expect(onset).not.toHaveBeenCalled();
    expect(choice('Advanced')).toHaveAttribute('aria-pressed', 'true');
  });

  it('changes nothing with Stay in Advanced or Escape', async () => {
    const user = userEvent.setup();
    const { onset } = mount(advanced);
    await user.click(choice('Simple'));
    await user.click(within(dialog()).getByRole('button', { name: 'Stay in Advanced' }));
    expect(screen.queryByRole('alertdialog')).toBeNull();
    await user.click(choice('Simple'));
    expect(within(dialog()).getByRole('radio', { name: 'Sun–Thu 18:30–07:30' })).toBeChecked();
    await user.keyboard('{Escape}');
    expect(screen.queryByRole('alertdialog')).toBeNull();
    expect(onset).not.toHaveBeenCalled();
    expect(choice('Advanced')).toHaveAttribute('aria-pressed', 'true');
    expect(pressed(2)).toEqual(['Friday', 'Saturday']);
  });

  it('switches to Simple with the chosen row', async () => {
    const user = userEvent.setup();
    const { onset } = mount(advanced);
    await user.click(choice('Simple'));
    await user.click(within(dialog()).getByRole('radio', { name: 'Fri–Sat 00:00–23:00' }));
    await user.click(within(dialog()).getByRole('button', { name: 'Switch to Simple' }));
    expect(onset.mock.calls).toEqual([
      ['schedule.days', ['Friday', 'Saturday']], ['schedule.start', '00:00'], ['schedule.stop_after', '23:00'], ['schedule.windows', []]
    ]);
    expect(screen.queryByRole('alertdialog')).toBeNull();
    expect(choice('Simple')).toHaveAttribute('aria-pressed', 'true');
    expect(screen.queryByRole('group', { name: 'Hours 1' })).toBeNull();
  });

  it('keeps the first row unless another is chosen, and names every other row as removed', async () => {
    const user = userEvent.setup();
    const { onset } = mount({ ...simple, windows: [...owner, 'Fri 09:00-09:00'] });
    await user.click(choice('Simple'));
    expect(dialog().querySelector('[data-lost]')).toHaveTextContent(/^Removed when you save: Fri–Sat 00:00–23:00, Fri 24 hours from 09:00\.$/);
    await user.click(within(dialog()).getByRole('button', { name: 'Switch to Simple' }));
    expect(onset.mock.calls).toEqual([['schedule.start', '18:30'], ['schedule.windows', []]]);
  });

  it('is read-only when the environment holds it', async () => {
    const user = userEvent.setup();
    const { onset, view } = mount(advanced, { locked: true });
    expect(choice('Simple')).toBeDisabled();
    expect(choice('Advanced')).toBeDisabled();
    expect(choice('Advanced')).toHaveAttribute('aria-pressed', 'true');
    expect(screen.getByText('Locked')).toBeVisible();
    expect(screen.queryByRole('button', { name: /^Remove hours/ })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Add hours' })).toBeNull();
    expect(day(1, 'Friday')).toHaveAttribute('aria-disabled', 'true');
    expect(time(1, 'Start')).toHaveAttribute('readonly');
    expect(time(2, 'Stop after')).toHaveAttribute('readonly');
    await user.click(day(1, 'Friday'));
    await user.click(choice('Simple'));
    expect(onset).not.toHaveBeenCalled();
    expect(screen.queryByRole('alertdialog')).toBeNull();
    view.unmount();
    mount(simple, { locked: true });
    expect(choice('Simple')).toBeDisabled();
    expect(choice('Advanced')).toBeDisabled();
    expect(choice('Simple')).toHaveAttribute('aria-pressed', 'true');
  });

  it('puts what Save said about a row at that row, as a sentence', () => {
    mount(advanced, { error: 'schedule.windows: row 2: pick at least one day' });
    expect(row(2)).toHaveAttribute('aria-invalid', 'true');
    expect(row(1)).not.toHaveAttribute('aria-invalid');
    const alert = screen.getByRole('alert');
    expect(alert).toHaveTextContent(/^Pick at least one day\.$/);
    expect(row(2)).toContainElement(alert);
    expect(row(2)).toHaveAccessibleDescription('Pick at least one day.');
    expect(document.body).not.toHaveTextContent('schedule.windows');
  });

  it('puts what Save said about all rows under them', () => {
    mount(advanced, { error: 'schedule.windows: at most 14 rows' });
    const alert = screen.getByRole('alert');
    expect(alert).toHaveTextContent(/^At most 14 rows\.$/);
    expect(row(1)).not.toContainElement(alert);
    expect(row(2)).not.toContainElement(alert);
    expect(row(2)).not.toHaveAttribute('aria-invalid');
    expect(row(2).compareDocumentPosition(alert) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  });

  it('gives a finger 44 px on a phone: the choice, Remove, Add hours and the answers of the question', async () => {
    mount(advanced);
    expect(choice('Simple').closest('.max-tab\\:\\[\\&_\\.seg-item\\]\\:min-h-11')).not.toBeNull();
    expect(screen.getByRole('button', { name: 'Remove hours 1' })).toHaveClass('max-tab:min-h-11');
    expect(screen.getByRole('button', { name: 'Add hours' })).toHaveClass('max-tab:min-h-11');
    await userEvent.setup().click(choice('Simple'));
    for (const name of ['Stay in Advanced', 'Switch to Simple']) expect(within(dialog()).getByRole('button', { name })).toHaveClass('max-tab:min-h-11');
    for (const radio of within(dialog()).getAllByRole('radio')) expect(radio.closest('label')).toHaveClass('max-tab:min-h-11');
  });
});
