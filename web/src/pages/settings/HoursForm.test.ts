import { fireEvent, render, screen, within } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import HoursForm from './HoursForm.svelte';

const sunToThu = ['Sunday', 'Monday', 'Tuesday', 'Wednesday', 'Thursday'];
const simple = { days: sunToThu, start: '17:00', stop_after: '07:30', timezone: 'Asia/Jerusalem', windows: [] as string[] };
const owner = ['Sun-Thu 18:30-07:30', 'Fri-Sat 00:00-23:00'];
const two = { ...simple, windows: owner };
type Props = { environment?: Record<string, string>; error?: { key: string; text: string } | null };

// mount shows the form over a schedule that takes what the form sets, as the Settings page does.
function mount(schedule: Record<string, unknown>, props: Props = {}) {
  const state = { schedule };
  const onset = vi.fn((key: string, value: unknown) => {
    state.schedule = { ...state.schedule, [key.split('.')[1]]: value };
    void view.rerender({ schedule: state.schedule });
  });
  const view = render(HoursForm, { schedule, onset, ...props });
  return { onset, state, view };
}

const lines = () => [...document.querySelectorAll<HTMLElement>('[data-row]')];
const line = (number: number) => lines()[number - 1];
const day = (number: number, name: string) => within(line(number)).getByRole('button', { name });
const pressed = (number: number) => within(line(number)).queryAllByRole('button', { pressed: true }).map((item) => item.getAttribute('data-day'));
const time = (number: number, name: string) => within(line(number)).getByLabelText(name);
const setTime = async (number: number, name: string, value: string) => {
  await fireEvent.focus(time(number, name));
  await fireEvent.input(time(number, name), { target: { value } });
  await fireEvent.blur(time(number, name));
};
const lengthOf = (number: number) => line(number).querySelector('[data-length]');
const add = () => screen.queryByRole('button', { name: 'Other days, other hours' });
const zone = () => screen.getByLabelText('Time zone', { selector: 'select' });
const zoneButton = () => screen.getByLabelText('Time zone', { selector: 'summary' });
const windowsOf = (onset: ReturnType<typeof mount>['onset']) => onset.mock.calls.filter(([key]) => key === 'schedule.windows').at(-1)?.[1];

describe('HoursForm', () => {
  it('shows the days, both times and the length in one line, without a label, a title or a choice', () => {
    mount(simple);
    expect(lines()).toHaveLength(1);
    expect(line(1)).toHaveAccessibleName('Sun–Thu 17:00–07:30');
    expect(pressed(1)).toEqual(sunToThu);
    expect(time(1, 'Start')).toHaveValue('17:00');
    expect(time(1, 'End')).toHaveValue('07:30');
    expect(lengthOf(1)).toHaveTextContent(/^14 h 30 m, to the next day$/);
    for (const gone of ['Hours', 'Hours 1', 'Runs on', 'Stop after', 'Simple', 'Advanced', 'Locked']) expect(screen.queryByText(gone)).toBeNull();
    for (const gone of ['Simple', 'Advanced', 'Every day', 'Weekend', 'Add hours']) expect(screen.queryByRole('button', { name: gone })).toBeNull();
    expect(screen.queryByRole('button', { name: /^Remove/ })).toBeNull();
    expect(document.querySelector('[data-next-day]')).toBeNull();
    const root = document.querySelector('[data-key="schedule.windows"]');
    expect(root).toHaveAttribute('tabindex', '-1');
    expect(root).toContainElement(line(1));
    // The one line is the three settings, so that what Save says about one of them finds its field.
    expect(within(line(1)).getByRole('group', { name: 'Days' })).toHaveAttribute('data-key', 'schedule.days');
    expect(time(1, 'Start')).toHaveAttribute('data-key', 'schedule.start');
    expect(time(1, 'End')).toHaveAttribute('data-key', 'schedule.stop_after');
  });

  it('draws the week as one strip: a block from evening to morning, midnight lines and the day names', () => {
    mount(two);
    const strip = screen.getByRole('img', { name: /^Open: Sun 18:30 to Mon 07:30; .* Thu 18:30 to Fri 23:00; Sat 00:00 to 23:00\.$/ });
    expect(strip).not.toHaveAttribute('tabindex');
    const blocks = [...strip.querySelectorAll<HTMLElement>('[data-open]')];
    expect(blocks).toHaveLength(6);
    // Sunday 18:30 is minute 1110 of the 10080 of a week, and Monday 07:30 is 780 minutes later.
    expect(parseFloat(blocks[0].style.left)).toBeCloseTo(1110 / 100.8, 3);
    expect(parseFloat(blocks[0].style.width)).toBeCloseTo(780 / 100.8, 3);
    expect(blocks[0]).toHaveClass('transition-[left,width]', 'duration-150');
    expect(strip.querySelectorAll('[data-midnight]')).toHaveLength(6);
    expect(strip.querySelector('[data-bar]')).toHaveClass('h-5', 'max-tab:h-6');
    expect([...document.querySelectorAll('[data-day-names] span')].map((name) => name.textContent)).toEqual(['Sun', 'Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat']);
  });

  it('shows what runs over the end of the week at its beginning too', () => {
    mount({ ...simple, days: ['Saturday'], start: '22:00', stop_after: '06:00' });
    const blocks = [...screen.getByRole('img', { name: 'Open: Sat 22:00 to Sun 06:00.' }).querySelectorAll<HTMLElement>('[data-open]')];
    expect(blocks.map((block) => Math.round(parseFloat(block.style.left) * 100.8))).toEqual([0, (6 * 24 + 22) * 60]);
    expect(blocks.map((block) => Math.round(parseFloat(block.style.width) * 100.8))).toEqual([6 * 60, 2 * 60]);
  });

  it('shows a line for every row, each with its length and its ×', () => {
    mount(two);
    expect(lines().map((item) => item.getAttribute('aria-label'))).toEqual(['Sun–Thu 18:30–07:30', 'Fri–Sat 00:00–23:00']);
    expect(pressed(2)).toEqual(['Friday', 'Saturday']);
    expect(time(2, 'Start')).toHaveValue('00:00');
    expect(time(2, 'End')).toHaveValue('23:00');
    expect(lengthOf(1)).toHaveTextContent(/^13 h, to the next day$/);
    expect(lengthOf(2)).toHaveTextContent(/^23 h$/);
    expect(within(line(1)).getByRole('button', { name: 'Remove Sun–Thu 18:30–07:30' })).toBeVisible();
    expect(within(line(2)).getByRole('button', { name: 'Remove Fri–Sat 00:00–23:00' })).toBeVisible();
    expect(time(1, 'Start')).toHaveAttribute('data-key', 'schedule.windows.0.start');
  });

  it('saves one line as days, start and stop_after, and never as a row', async () => {
    const user = userEvent.setup();
    const { onset } = mount(simple);
    await user.click(day(1, 'Friday'));
    expect(onset.mock.calls).toEqual([['schedule.days', [...sunToThu, 'Friday']]]);
    await setTime(1, 'Start', '1830');
    expect(onset).toHaveBeenLastCalledWith('schedule.start', '18:30');
    await setTime(1, 'End', '8');
    expect(onset).toHaveBeenLastCalledWith('schedule.stop_after', '08:00');
    expect(windowsOf(onset)).toBeUndefined();
    expect(line(1)).toHaveAccessibleName('Sun–Fri 18:30–08:00');
    expect(lengthOf(1)).toHaveTextContent('13 h 30 m, to the next day');
    expect(screen.getByRole('img')).toHaveAccessibleName(/^Open: Sun 18:30 to Mon 08:00; /);
  });

  it('adds a line with the days nobody has and the times of the line above, and puts the focus on it', async () => {
    const user = userEvent.setup();
    const { onset } = mount({ ...simple, start: '18:30' });
    expect(add()).toHaveTextContent(/^\s*Other days, other hours$/);
    await user.click(add() as HTMLElement);
    expect(onset.mock.calls).toEqual([['schedule.windows', ['Sun-Thu 18:30-07:30', 'Fri-Sat 18:30-07:30']]]);
    expect(pressed(2)).toEqual(['Friday', 'Saturday']);
    expect(line(2)).toHaveFocus();
    await setTime(2, 'Start', '00:00');
    await setTime(2, 'End', '23:00');
    expect(windowsOf(onset)).toEqual(owner);
    expect(lines().every((item) => within(item).queryByRole('button', { name: /^Remove/ }))).toBe(true);
  });

  it('lets a day belong to one line: picking it takes it from the line that had it', async () => {
    const user = userEvent.setup();
    const { onset } = mount(two);
    await user.click(day(1, 'Friday'));
    expect(onset).toHaveBeenLastCalledWith('schedule.windows', ['Sun-Fri 18:30-07:30', 'Sat 00:00-23:00']);
    expect(pressed(2)).toEqual(['Saturday']);
    await user.click(day(1, 'Monday'));
    expect(onset).toHaveBeenLastCalledWith('schedule.windows', ['Sun,Tue-Fri 18:30-07:30', 'Sat 00:00-23:00']);
  });

  it('shows a day that a file has in two rows as it is', () => {
    mount({ ...simple, windows: ['Mon-Tue 08:00-10:00', 'Tue 14:00-16:00'] });
    expect(pressed(1)).toEqual(['Monday', 'Tuesday']);
    expect(pressed(2)).toEqual(['Tuesday']);
  });

  it('gives the days that are dragged over to the line, and takes them from the other', async () => {
    const { onset } = mount(two);
    await fireEvent.pointerDown(day(2, 'Wednesday'), { button: 0 });
    await fireEvent.pointerOver(day(2, 'Thursday'));
    await fireEvent.pointerUp(window);
    expect(windowsOf(onset)).toEqual(['Sun-Tue 18:30-07:30', 'Wed-Sat 00:00-23:00']);
  });

  it('hides the add line while a line has no day, and tells that line to pick its days', async () => {
    const user = userEvent.setup();
    const { onset } = mount(two);
    await user.click(add() as HTMLElement);
    expect(windowsOf(onset)).toEqual([...owner, ' 00:00-23:00']);
    expect(line(3)).toHaveFocus();
    expect(lengthOf(3)).toHaveTextContent(/^Pick its days$/);
    expect(line(3)).toHaveAccessibleName('Hours without a day');
    expect(add()).toBeNull();
    await user.click(day(3, 'Saturday'));
    expect(windowsOf(onset)).toEqual(['Sun-Thu 18:30-07:30', 'Fri 00:00-23:00', 'Sat 00:00-23:00']);
    expect(add()).not.toBeNull();
  });

  it('says that nothing starts by itself when the only line has no day', async () => {
    const { onset } = mount({ ...simple, days: ['Monday'] });
    await userEvent.setup().click(day(1, 'Monday'));
    expect(onset.mock.calls).toEqual([['schedule.days', []]]);
    expect(lengthOf(1)).toHaveTextContent(/^No day picked: nothing starts by itself\.$/);
    expect(screen.getByRole('img')).toHaveAccessibleName('Never open.');
    expect(add()).toBeNull();
  });

  it('takes 14 lines at most', async () => {
    const thirteen = Array.from({ length: 13 }, (_, index) => `Mon ${String(index).padStart(2, '0')}:00-${String(index).padStart(2, '0')}:30`);
    const { onset } = mount({ ...simple, windows: [...thirteen.slice(0, 12), 'Tue 12:00-12:30'] });
    await userEvent.setup().click(add() as HTMLElement);
    expect(windowsOf(onset)).toHaveLength(14);
    expect(lines()).toHaveLength(14);
    expect(add()).toBeNull();
  });

  it('removes a line and puts the focus on the add line; the last line has no ×', async () => {
    const user = userEvent.setup();
    const { onset } = mount({ ...simple, windows: [...owner, 'Mon 12:00-13:00'] });
    await user.click(screen.getByRole('button', { name: 'Remove Mon 12:00–13:00' }));
    expect(onset.mock.calls).toEqual([['schedule.windows', owner]]);
    expect(add()).toHaveFocus();
    // The line that is left is the three settings again, and the rows go.
    await user.click(screen.getByRole('button', { name: 'Remove Sun–Thu 18:30–07:30' }));
    expect(onset.mock.calls.slice(1)).toEqual([
      ['schedule.days', ['Friday', 'Saturday']], ['schedule.start', '00:00'], ['schedule.stop_after', '23:00'], ['schedule.windows', []]
    ]);
    expect(lines()).toHaveLength(1);
    expect(pressed(1)).toEqual(['Friday', 'Saturday']);
    expect(screen.queryByRole('button', { name: /^Remove/ })).toBeNull();
    expect(add()).toHaveFocus();
  });

  it('shows a file with one row as it is, and makes it the three settings when somebody changes it', async () => {
    const { onset } = mount({ ...simple, windows: ['Fri-Sat 00:00-23:00'] });
    expect(lines()).toHaveLength(1);
    expect(pressed(1)).toEqual(['Friday', 'Saturday']);
    expect(time(1, 'Start')).toHaveValue('00:00');
    expect(onset).not.toHaveBeenCalled();
    await setTime(1, 'End', '22:00');
    expect(onset.mock.calls).toEqual([
      ['schedule.days', ['Friday', 'Saturday']], ['schedule.start', '00:00'], ['schedule.stop_after', '22:00'], ['schedule.windows', []]
    ]);
  });

  it('is read-only when the environment holds the rows, and names the variable', async () => {
    const user = userEvent.setup();
    const { onset } = mount(two, { environment: { 'schedule.windows': 'NIGHTAGENT_SCHEDULE_WINDOWS', 'schedule.timezone': 'TZ' } });
    expect(screen.getByText('NIGHTAGENT_SCHEDULE_WINDOWS')).toBeVisible();
    expect(screen.getByText('TZ')).toBeVisible();
    expect(screen.queryByRole('button', { name: /^Remove/ })).toBeNull();
    expect(add()).toBeNull();
    expect(day(1, 'Friday')).toHaveAttribute('aria-disabled', 'true');
    expect(time(1, 'Start')).toHaveAttribute('readonly');
    expect(time(2, 'End')).toHaveAttribute('readonly');
    expect(zone()).toBeDisabled();
    await user.click(day(1, 'Friday'));
    await fireEvent.keyDown(time(1, 'Start'), { key: 'ArrowUp' });
    expect(onset).not.toHaveBeenCalled();
  });

  it('keeps a time that is not one under its line, and out of the three settings', async () => {
    const { onset } = mount(simple);
    await setTime(1, 'Start', '25:00');
    expect(time(1, 'Start')).toHaveValue('25:00');
    expect(time(1, 'Start')).toHaveAttribute('aria-invalid', 'true');
    const alert = within(line(1)).getByRole('alert');
    expect(alert).toHaveTextContent(/^“25:00” is not a time\. Write it like 18:30\.$/);
    expect(time(1, 'Start')).toHaveAccessibleDescription('“25:00” is not a time. Write it like 18:30.');
    // The line waits as a row with a gap, which Save refuses: 17:00 is not saved in its place.
    expect(onset.mock.calls).toEqual([['schedule.windows', ['Sun-Thu -07:30']]]);
    expect(lengthOf(1)).toHaveTextContent(/^$/);
    expect(screen.getByRole('img')).toHaveAccessibleName('Never open.');
    await setTime(1, 'Start', '18.30');
    expect(onset.mock.calls.slice(1)).toEqual([['schedule.start', '18:30'], ['schedule.windows', []]]);
    expect(within(line(1)).queryByRole('alert')).toBeNull();
  });

  it('keeps an end that is not a time out of the rows too', async () => {
    const { onset } = mount(two);
    await setTime(2, 'End', '6:30 xm');
    expect(windowsOf(onset)).toEqual(['Sun-Thu 18:30-07:30', 'Fri-Sat 00:00-']);
    expect(within(line(2)).getByRole('alert')).toHaveTextContent('“6:30 xm” is not a time. Write it like 18:30.');
    expect(within(line(1)).queryByRole('alert')).toBeNull();
    await setTime(2, 'End', '6:30 pm');
    expect(windowsOf(onset)).toEqual(['Sun-Thu 18:30-07:30', 'Fri-Sat 00:00-18:30']);
  });

  it('reads an empty end as 24 hours, and keeps a line of 24 hours at 24 hours when its start changes', async () => {
    const { onset } = mount(two);
    await setTime(1, 'End', '');
    expect(windowsOf(onset)).toEqual(['Sun-Thu 18:30-18:30', 'Fri-Sat 00:00-23:00']);
    expect(time(1, 'End')).toHaveValue('18:30');
    expect(lengthOf(1)).toHaveTextContent(/^24 h$/);
    expect(line(1)).toHaveAccessibleName('Sun–Thu 24 hours from 18:30');
    await setTime(1, 'Start', '9');
    expect(windowsOf(onset)).toEqual(['Sun-Thu 09:00-09:00', 'Fri-Sat 00:00-23:00']);
    expect(within(line(1)).queryByRole('alert')).toBeNull();
  });

  it('keeps the end when the start passes through it on its way', async () => {
    const { onset } = mount(two);
    await setTime(1, 'End', '01:00');
    await fireEvent.focus(time(1, 'Start'));
    for (const value of ['1', '12', '123', '1230']) await fireEvent.input(time(1, 'Start'), { target: { value } });
    expect(windowsOf(onset)).toEqual(['Sun-Thu 12:30-01:00', 'Fri-Sat 00:00-23:00']);
    await setTime(1, 'End', '13:30');
    await fireEvent.focus(time(1, 'Start'));
    for (let press = 0; press < 4; press += 1) await fireEvent.keyDown(time(1, 'Start'), { key: 'ArrowUp' });
    expect(windowsOf(onset)).toEqual(['Sun-Thu 14:30-13:30', 'Fri-Sat 00:00-23:00']);
  });

  it('shows 24 hours for the three settings without a stop, and leaves the stop empty when the start changes', async () => {
    const { onset } = mount({ ...simple, stop_after: '' });
    expect(time(1, 'End')).toHaveValue('17:00');
    expect(lengthOf(1)).toHaveTextContent(/^24 h$/);
    await setTime(1, 'Start', '09:00');
    expect(onset.mock.calls).toEqual([['schedule.start', '09:00']]);
    expect(time(1, 'End')).toHaveValue('09:00');
  });

  it('puts what Save said about a row under that line, as a sentence', () => {
    mount(two, { error: { key: 'schedule.windows', text: 'schedule.windows: row 2: pick at least one day' } });
    expect(line(2)).toHaveAttribute('aria-invalid', 'true');
    expect(line(1)).not.toHaveAttribute('aria-invalid');
    const alert = screen.getByRole('alert');
    expect(alert).toHaveTextContent(/^Pick at least one day\.$/);
    expect(line(2)).toContainElement(alert);
    expect(line(2)).toHaveAccessibleDescription('Pick at least one day.');
    expect(document.body).not.toHaveTextContent('schedule.windows');
  });

  it('puts what Save said about all rows under them', () => {
    mount(two, { error: { key: 'schedule.windows', text: 'schedule.windows: at most 14 rows' } });
    const alert = screen.getByRole('alert');
    expect(alert).toHaveTextContent(/^At most 14 rows\.$/);
    expect(lines().some((item) => item.contains(alert) || item.hasAttribute('aria-invalid'))).toBe(false);
    expect(line(2).compareDocumentPosition(alert) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  });

  it.each([
    ['schedule.days', () => within(line(1)).getByRole('group', { name: 'Days' })],
    ['schedule.start', () => time(1, 'Start')],
    ['schedule.stop_after', () => time(1, 'End')]
  ])('puts what Save said about %s under the one line, at its field', (key, field) => {
    mount(simple, { error: { key, text: `${key} is refused.` } });
    const alert = within(line(1)).getByRole('alert');
    expect(alert).toHaveTextContent(`${key} is refused.`);
    expect(field()).toHaveAttribute('aria-invalid', 'true');
    expect(field()).toHaveAccessibleDescription(`${key} is refused.`);
  });

  it('has the time zone at the end of the add line: the shared list of zones, and a setting like the others', async () => {
    const { onset } = mount(simple, { error: { key: 'schedule.timezone', text: 'schedule.timezone: unknown time zone Mars/Olympus' } });
    expect(zone()).toHaveValue('Asia/Jerusalem');
    expect(zone()).toHaveAttribute('data-key', 'schedule.timezone');
    expect(zone()).toHaveAttribute('id', 'setting-schedule-timezone');
    expect([...zone().querySelectorAll('option')].map((option) => option.getAttribute('value'))).toContain('UTC');
    expect(zoneButton()).toHaveTextContent('Asia/Jerusalem');
    expect(zoneButton().querySelector('use')).toHaveAttribute('href', '#i-globe');
    expect(zoneButton().closest('[data-tz]')).toContainElement(zone());
    expect(document.querySelector('datalist')).toBeNull();
    expect(screen.queryByText('Time zone')).toBeNull();
    // A refused zone shows its list, so the focus can go into it.
    expect(zoneButton()).toHaveAttribute('aria-expanded', 'true');
    expect(zone()).toHaveAttribute('aria-invalid', 'true');
    expect(zone()).toHaveAccessibleDescription('schedule.timezone: unknown time zone Mars/Olympus');
    expect(add()?.parentElement).toContainElement(zone());
    await fireEvent.change(zone(), { target: { value: 'UTC' } });
    expect(onset.mock.calls).toEqual([['schedule.timezone', 'UTC']]);
  });

  it('names an entry of schedule.days that is not a weekday, and drops it with the next change of the days', async () => {
    const { onset } = mount({ ...simple, days: ['Monday', 'Funday'] });
    expect(pressed(1)).toEqual(['Monday']);
    expect(document.querySelector('[data-others]')).toHaveTextContent(/^Not a weekday: Funday\. A change of the days removes it\.$/);
    await userEvent.setup().click(day(1, 'Tuesday'));
    expect(onset.mock.calls).toEqual([['schedule.days', ['Monday', 'Tuesday']]]);
    expect(document.querySelector('[data-others]')).toBeNull();
  });

  it('gives a finger 44 px on a phone: the days, the times, × and the add line, with the time zone under it', () => {
    mount(two);
    expect(day(1, 'Monday')).toHaveClass('max-tab:h-11');
    expect(time(1, 'Start').parentElement).toHaveClass('max-tab:h-11');
    expect(screen.getByRole('button', { name: 'Remove Sun–Thu 18:30–07:30' })).toHaveClass('max-tab:size-11');
    expect(add()).toHaveClass('max-tab:min-h-11');
    expect(zoneButton().closest('[data-tz]')?.parentElement).toHaveClass('max-tab:self-end');
    expect(add()?.parentElement).toHaveClass('max-tab:flex-col');
  });

  it('shows UTC for a schedule without a zone, and takes a zone typed in full', async () => {
    const user = userEvent.setup();
    const { onset } = mount({ ...simple, timezone: '' });
    expect(zoneButton()).toHaveAccessibleName('Time zone UTC');
    await user.click(zoneButton());
    expect(zone()).toHaveValue('UTC');
    await user.type(screen.getByRole('searchbox', { name: 'Search time zones' }), 'Etc/Nowhere{Enter}');
    expect(onset).toHaveBeenLastCalledWith('schedule.timezone', 'Etc/Nowhere');
  });
});
