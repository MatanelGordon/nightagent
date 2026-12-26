import { fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { get } from 'svelte/store';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { dismiss, notices } from '../../lib/notices';
import { showValue } from './assistant';
import { describeFor, keysFor, labelFor } from './metadata';
import type { SettingsValues } from './metadata';
import SettingsPage from './SettingsPage.svelte';

const json = (body: unknown, status = 200) => Response.json(body, { status });
const sunToThu = ['Sunday', 'Monday', 'Tuesday', 'Wednesday', 'Thursday'];
const owner = ['Sun-Thu 18:30-07:30', 'Fri-Sat 00:00-23:00'];
const ownerWords = 'Sun–Thu 18:30–07:30, Fri–Sat 00:00–23:00';

// service is a NightAgent whose hours are Sun–Thu 17:00–07:30, as the three simple settings. elsewhere saves as another tab does.
function service(schedule: Record<string, unknown> = {}, environment: Record<string, string> = {}) {
  const state = {
    values: {
      schedule: { windows: [] as string[], days: sunToThu, start: '17:00', stop_after: '07:30', timezone: 'UTC', ...schedule },
      chains: { max_parallel_chains: 2 },
      budget: { max_retries: 3 }
    } as SettingsValues,
    tag: 1,
    queued: [] as string[],
    refuse: '',
    puts: [] as Array<{ body: SettingsValues; tag: string | null }>
  };
  const elsewhere = (changes: SettingsValues) => {
    state.values = Object.fromEntries(Object.entries(state.values).map(([group, items]) => [group, { ...items, ...changes[group] }]));
    state.tag += 1;
  };
  const settings = () => json({ values: state.values, etag: `"${state.tag}"`, environment, harness_presets: [], restart_required: false });
  const hours = (values: Record<string, unknown>) => (values.windows as string[]).length > 0 || (values.days as string[]).length > 0;
  vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const call = `${init?.method ?? 'GET'} ${new URL(String(input)).pathname.replace('/api/', '')}`;
    const tag = new Headers(init?.headers).get('If-Match');
    const body = init?.body ? JSON.parse(String(init.body)) : undefined;
    switch (call) {
      case 'GET settings': return settings();
      case 'PUT settings':
        state.puts.push({ body, tag });
        if (tag !== `"${state.tag}"`) return json({ error: 'The settings changed elsewhere.', code: 'settings_changed' }, 412);
        if (state.refuse) return json({ error: state.refuse }, 400);
        if (state.queued.length && hours(state.values.schedule) && !hours({ ...state.values.schedule, ...body.schedule })) {
          return json({ error: 'Prompts are waiting.', code: 'queue_waiting' }, 409);
        }
        elsewhere(body);
        return settings();
      case 'GET status': return json({ start: { ok: true } });
      case 'GET queue': return json({
        revision: 'queue', chains: [], by_name: { source: '', waiting: 0 }, issue: null, entries: state.queued.map((name) => ({ id: name, name }))
      });
      default: return json({ error: `unexpected ${call}` }, 404);
    }
  }));
  return { state, elsewhere };
}

const lines = () => [...document.querySelectorAll<HTMLElement>('[data-row]')];
const line = (number: number) => lines()[number - 1];
// The form is there once the settings are read.
const form = async () => { await screen.findByRole('img'); return document.querySelector('[data-key="schedule.windows"]') as HTMLElement; };
const names = () => lines().map((item) => item.getAttribute('aria-label'));
const pressed = (number: number) => within(line(number)).queryAllByRole('button', { pressed: true }).map((item) => item.getAttribute('data-day'));
const time = (number: number, name: string) => within(line(number)).getByLabelText(name) as HTMLInputElement;
const setTime = async (number: number, name: string, value: string) => {
  await fireEvent.input(time(number, name), { target: { value } });
  await fireEvent.blur(time(number, name));
};
const add = () => screen.getByRole('button', { name: 'Other days, other hours' });
const bar = () => screen.getByRole('region', { name: 'Unsaved changes' });
const noBar = () => expect(screen.queryByRole('region', { name: 'Unsaved changes' })).toBeNull();
const save = () => fireEvent.click(within(bar()).getByRole('button', { name: 'Save' }));
const saved = () => screen.findByText('Settings saved.');
const conflict = () => screen.findByRole('alertdialog', { name: 'These settings changed in another tab or program' });

beforeEach(() => get(notices).forEach((notice) => dismiss(notice.id)));
afterEach(() => { vi.unstubAllGlobals(); window.location.hash = ''; });

describe('Working hours', () => {
  it('is one form without labels: the strip, the line of the three settings, and the time zone on the add line', async () => {
    service();
    render(SettingsPage);
    const root = await form();
    expect(screen.getByText('When prompts start by themselves.', { selector: 'p' })).toBeVisible();
    expect(names()).toEqual(['Sun–Thu 17:00–07:30']);
    expect(pressed(1)).toEqual(sunToThu);
    expect(time(1, 'Start')).toHaveValue('17:00');
    expect(time(1, 'End')).toHaveValue('07:30');
    expect(root).toContainElement(screen.getByLabelText('Time zone'));
    expect(screen.getByLabelText('Time zone')).toHaveValue('UTC');
    // The four settings and the time zone have no field of their own below, and no label or info button.
    for (const gone of ['Hours by day', 'Weekdays', 'Start', 'End', 'Time zone', 'Hours', 'Locked']) expect(screen.queryByText(gone)).toBeNull();
    expect(document.querySelectorAll('[data-key^="schedule."]')).toHaveLength(5);
    for (const name of ['Start', 'End', 'Time zone', 'Weekdays', 'Hours by day']) expect(screen.queryByRole('button', { name: `About ${name}` })).toBeNull();
    expect(root.compareDocumentPosition(screen.getByLabelText('Prompts at once')) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    noBar();
  });

  it('shows the rows of a file as lines', async () => {
    service({ windows: owner });
    render(SettingsPage);
    await form();
    expect(names()).toEqual(['Sun–Thu 18:30–07:30', 'Fri–Sat 00:00–23:00']);
    expect(pressed(2)).toEqual(['Friday', 'Saturday']);
    noBar();
  });

  it('saves the hours of the owner from the default ones as the rows alone, in one click and three times', async () => {
    const user = userEvent.setup();
    const { state } = service();
    render(SettingsPage);
    await form();
    await setTime(1, 'Start', '18:30');
    await user.click(add());
    expect(line(2)).toHaveFocus();
    expect(pressed(2)).toEqual(['Friday', 'Saturday']);
    await setTime(2, 'Start', '00:00');
    await setTime(2, 'End', '23:00');
    expect(names()).toEqual(['Sun–Thu 18:30–07:30', 'Fri–Sat 00:00–23:00']);
    // The Start of the one line is not shown any more, so it is neither counted nor sent.
    expect(bar()).toHaveTextContent('1 change');
    await save();
    await saved();
    expect(state.puts).toEqual([{ body: { schedule: { windows: owner } }, tag: '"1"' }]);
    expect(names()).toEqual(['Sun–Thu 18:30–07:30', 'Fri–Sat 00:00–23:00']);
    noBar();
  });

  it('saves one line as the three settings and no rows, after a line is removed', async () => {
    const user = userEvent.setup();
    const { state } = service({ windows: owner });
    render(SettingsPage);
    await form();
    await user.click(screen.getByRole('button', { name: 'Remove Sun–Thu 18:30–07:30' }));
    expect(add()).toHaveFocus();
    expect(names()).toEqual(['Fri–Sat 00:00–23:00']);
    expect(bar()).toHaveTextContent('4 changes');
    await save();
    await saved();
    expect(state.puts).toEqual([{ body: { schedule: { windows: [], days: ['Friday', 'Saturday'], start: '00:00', stop_after: '23:00' } }, tag: '"1"' }]);
    expect(names()).toEqual(['Fri–Sat 00:00–23:00']);
  });

  it('leaves a file with one row as it is until somebody changes it', async () => {
    const user = userEvent.setup();
    const { state } = service({ windows: ['Fri-Sat 00:00-23:00'] });
    render(SettingsPage);
    await form();
    expect(names()).toEqual(['Fri–Sat 00:00–23:00']);
    noBar();
    await user.click(within(line(1)).getByRole('button', { name: 'Thursday' }));
    await save();
    await saved();
    expect(state.values.schedule).toMatchObject({ windows: [], days: ['Thursday', 'Friday', 'Saturday'], start: '00:00', stop_after: '23:00' });
  });

  it('counts no change when a line is added and removed again, and Discard goes back to what is saved', async () => {
    const user = userEvent.setup();
    service();
    render(SettingsPage);
    await form();
    await user.click(add());
    expect(bar()).toHaveTextContent('1 change');
    await user.click(screen.getByRole('button', { name: 'Remove Fri–Sat 17:00–07:30' }));
    noBar();
    await user.click(add());
    await setTime(1, 'Start', '18:30');
    await user.click(within(bar()).getByRole('button', { name: 'Discard' }));
    expect(names()).toEqual(['Sun–Thu 17:00–07:30']);
    expect(time(1, 'Start')).toHaveValue('17:00');
  });

  it('never saves another time in the place of one that is not a time', async () => {
    const { state } = service();
    state.refuse = 'schedule.windows: row 1: pick a stop time';
    render(SettingsPage);
    await form();
    await setTime(1, 'End', '26:00');
    await save();
    await waitFor(() => expect(state.puts).toEqual([{ body: { schedule: { windows: ['Sun-Thu 17:00-'] } }, tag: '"1"' }]));
    await waitFor(() => expect(document.querySelector('[data-key="schedule.windows"]')).toHaveFocus());
    expect(time(1, 'End')).toHaveValue('26:00');
    // The line says what is wrong with the text, which is more than the row that Save refused.
    expect(within(line(1)).getByRole('alert')).toHaveTextContent(/^“26:00” is not a time\. Write it like 18:30\.$/);
    expect(state.values.schedule).toMatchObject({ windows: [], stop_after: '07:30' });
  });

  it('puts what Save refuses about a row under its line as a sentence, with the focus on the form', async () => {
    const user = userEvent.setup();
    const { state } = service({ windows: owner });
    state.refuse = 'schedule.windows: row 2: pick at least one day';
    render(SettingsPage);
    await form();
    await user.click(within(line(2)).getByRole('button', { name: 'Friday' }));
    await user.click(within(line(2)).getByRole('button', { name: 'Saturday' }));
    await save();
    const alert = await screen.findByRole('alert');
    expect(alert).toHaveTextContent(/^Pick at least one day\.$/);
    expect(line(2)).toContainElement(alert);
    expect(line(2)).toHaveAttribute('aria-invalid', 'true');
    expect(document.querySelector('[data-key="schedule.windows"]')).toHaveFocus();
    expect(document.body).not.toHaveTextContent('schedule.windows: row 2');
    expect(state.puts).toEqual([{ body: { schedule: { windows: ['Sun-Thu 18:30-07:30', ' 00:00-23:00'] } }, tag: '"1"' }]);
    expect(bar()).toHaveTextContent('1 change');
    // The next edit of the rows takes the sentence away.
    await user.click(within(line(2)).getByRole('button', { name: 'Friday' }));
    expect(screen.queryByRole('alert')).toBeNull();
    expect(line(2)).not.toHaveAttribute('aria-invalid');
  });

  it('says so in a notice when Save refuses one of the three settings while the rows have no field for it', async () => {
    const user = userEvent.setup();
    const { state } = service({ windows: owner });
    state.refuse = 'schedule.start: use a 24-hour time such as 17:00';
    render(SettingsPage);
    await form();
    await user.click(within(line(1)).getByRole('button', { name: 'Thursday' }));
    await save();
    await waitFor(() => expect(get(notices).find(({ key }) => key === 'action:settings-save')).toMatchObject({
      tone: 'error', text: 'The settings were not saved. Try again.', detail: state.refuse
    }));
    expect(screen.queryByRole('alert')).toBeNull();
  });

  it('neither counts nor sends what the one line left unsaved while rows count, and has it again as one line', async () => {
    const user = userEvent.setup();
    const { state } = service();
    render(SettingsPage);
    await form();
    await setTime(1, 'End', '08:00');
    expect(bar()).toHaveTextContent('1 change');
    await user.click(add());
    expect(bar()).toHaveTextContent('1 change');
    await save();
    await saved();
    expect(state.puts).toEqual([{ body: { schedule: { windows: ['Sun-Thu 17:00-08:00', 'Fri-Sat 17:00-08:00'] } }, tag: '"1"' }]);
    noBar();
    await user.click(screen.getByRole('button', { name: 'Remove Fri–Sat 17:00–08:00' }));
    expect(time(1, 'End')).toHaveValue('08:00');
    expect(bar()).toHaveTextContent('2 changes');
    await save();
    await waitFor(() => expect(state.puts.at(-1)?.body).toEqual({ schedule: { windows: [], stop_after: '08:00' } }));
  });

  it('is read-only when the environment holds the rows, and says which variable', async () => {
    const user = userEvent.setup();
    service({ windows: owner }, { 'schedule.windows': 'NIGHTAGENT_SCHEDULE_WINDOWS' });
    render(SettingsPage);
    await form();
    expect(pressed(1)).toEqual(sunToThu);
    expect(time(1, 'Start')).toHaveAttribute('readonly');
    expect(screen.queryByRole('button', { name: 'Other days, other hours' })).toBeNull();
    expect(screen.queryByRole('button', { name: /^Remove/ })).toBeNull();
    expect(screen.getAllByText('NIGHTAGENT_SCHEDULE_WINDOWS')).toHaveLength(1);
    await user.click(within(line(1)).getByRole('button', { name: 'Friday' }));
    noBar();
  });

  it('keeps one line as a row when the environment holds one of the three settings', async () => {
    const user = userEvent.setup();
    const { state } = service({}, { 'schedule.days': 'NIGHTAGENT_SCHEDULE_DAYS' });
    render(SettingsPage);
    await form();
    expect(screen.getByText('NIGHTAGENT_SCHEDULE_DAYS')).toBeVisible();
    await user.click(within(line(1)).getByRole('button', { name: 'Friday' }));
    await save();
    await saved();
    expect(state.puts).toEqual([{ body: { schedule: { windows: ['Sun-Fri 17:00-07:30'] } }, tag: '"1"' }]);
  });

  it('puts all four settings back with Keep the saved hours, when prompts wait and the change leaves no hours', async () => {
    const user = userEvent.setup();
    const { state } = service({ windows: owner });
    state.queued = ['one.md'];
    render(SettingsPage);
    await form();
    await user.click(screen.getByRole('button', { name: 'Remove Fri–Sat 00:00–23:00' }));
    for (const name of sunToThu) await user.click(within(line(1)).getByRole('button', { name }));
    expect(within(line(1)).getByText('No day picked: nothing starts by itself.')).toBeVisible();
    expect(bar()).toHaveTextContent('3 changes');
    await save();
    const dialog = await screen.findByRole('alertdialog', { name: 'Save without a weekday?' });
    expect(within(dialog).queryByRole('button', { name: 'Keep the weekdays' })).toBeNull();
    await user.click(within(dialog).getByRole('button', { name: 'Keep the saved hours' }));
    expect(names()).toEqual(['Sun–Thu 18:30–07:30', 'Fri–Sat 00:00–23:00']);
    noBar();
    expect(state.values.schedule.windows).toEqual(owner);
  });

  it('keeps an edit of Start with Keep the weekdays while there are no rows', async () => {
    const user = userEvent.setup();
    const { state } = service();
    state.queued = ['one.md'];
    render(SettingsPage);
    await form();
    await setTime(1, 'Start', '21:00');
    for (const name of sunToThu) await user.click(within(line(1)).getByRole('button', { name }));
    await save();
    await user.click(within(await screen.findByRole('alertdialog', { name: 'Save without a weekday?' })).getByRole('button', { name: 'Keep the weekdays' }));
    expect(names()).toEqual(['Sun–Thu 21:00–07:30']);
    expect(bar()).toHaveTextContent('1 change');
  });

  it('asks about the working hours as one, and says them in words: one line as its row, its times also without a weekday', async () => {
    const user = userEvent.setup();
    const { elsewhere, state } = service({ windows: owner });
    render(SettingsPage);
    await form();
    await user.click(screen.getByRole('button', { name: 'Remove Sun–Thu 18:30–07:30' }));
    elsewhere({ schedule: { windows: [], days: [] } });
    await save();
    expect(within(await conflict()).getByRole('listitem')).toHaveTextContent('Working hours Latest No weekday, 17:00–07:30 Mine Fri–Sat 00:00–23:00');
    await user.keyboard('{Escape}');
    elsewhere({ schedule: { days: sunToThu } });
    await save();
    const dialog = await conflict();
    expect(within(dialog).getByRole('listitem')).toHaveTextContent('Working hours Latest Sun–Thu 17:00–07:30 Mine Fri–Sat 00:00–23:00');
    await user.click(within(dialog).getByRole('button', { name: 'Use the latest version' }));
    await waitFor(() => expect(names()).toEqual(['Sun–Thu 17:00–07:30']));
    expect(state.puts).toHaveLength(2);
  });

  // Two tabs read the rows of the owner. The other one kept the first row alone and saved; this one keeps
  // the second.
  async function secondRowAfterFirst() {
    const user = userEvent.setup();
    const { elsewhere, state } = service({ windows: owner });
    render(SettingsPage);
    await form();
    await user.click(screen.getByRole('button', { name: 'Remove Sun–Thu 18:30–07:30' }));
    elsewhere({ schedule: { windows: [], start: '18:30' } });
    await save();
    const dialog = await conflict();
    expect(within(dialog).getAllByRole('listitem')).toHaveLength(1);
    expect(dialog).toHaveTextContent('Working hours Latest Sun–Thu 18:30–07:30 Mine Fri–Sat 00:00–23:00');
    return { user, state, dialog };
  }

  it('takes all four settings of the hours from the latest version, so no tab saves hours that nobody chose', async () => {
    const { user, state, dialog } = await secondRowAfterFirst();
    await user.click(within(dialog).getByRole('button', { name: 'Use the latest version' }));
    expect(await screen.findByText('The form shows the latest settings. Nothing was saved.')).toBeVisible();
    expect(names()).toEqual(['Sun–Thu 18:30–07:30']);
    noBar();
    expect(state.puts).toHaveLength(1);
    expect(state.values.schedule).toMatchObject({ windows: [], days: sunToThu, start: '18:30', stop_after: '07:30' });
  });

  it('saves all four settings of the hours as this form says them with Keep mine', async () => {
    const { user, state, dialog } = await secondRowAfterFirst();
    await user.click(within(dialog).getByRole('button', { name: 'Keep mine' }));
    await saved();
    expect(state.puts.at(-1)?.tag).toBe('"2"');
    expect(state.values.schedule).toMatchObject({ windows: [], days: ['Friday', 'Saturday'], start: '00:00', stop_after: '23:00' });
  });

  it('asks also when the other tab changed another setting of the hours than this one, and never merges them', async () => {
    const user = userEvent.setup();
    const { elsewhere, state } = service();
    render(SettingsPage);
    await form();
    await setTime(1, 'End', '08:00');
    elsewhere({ schedule: { start: '18:30' } });
    await save();
    const dialog = await conflict();
    expect(within(dialog).getByRole('listitem')).toHaveTextContent('Working hours Latest Sun–Thu 18:30–07:30 Mine Sun–Thu 17:00–08:00');
    expect(state.puts).toHaveLength(1);
    await user.click(within(dialog).getByRole('button', { name: 'Keep mine' }));
    await saved();
    expect(state.puts.at(-1)).toEqual({ body: { schedule: { start: '17:00', stop_after: '08:00' } }, tag: '"2"' });
    expect(state.values.schedule).toMatchObject({ windows: [], days: sunToThu, start: '17:00', stop_after: '08:00' });
  });
});

describe('the setting schedule.windows', () => {
  it('comes first in Working hours and has a name and a help for the assistant', () => {
    const values = { schedule: { days: [], start: '', stop_after: '', timezone: '', windows: [] } };
    expect(keysFor(values, 'schedule')).toEqual(['schedule.windows', 'schedule.days', 'schedule.start', 'schedule.stop_after', 'schedule.timezone']);
    expect(labelFor('schedule.windows')).toBe('Hours by day');
    expect(['schedule.days', 'schedule.start', 'schedule.stop_after'].map(labelFor)).toEqual(['Weekdays', 'Start', 'End']);
    expect(describeFor('schedule.windows')).toBe(
      'Hours by day. Rows of days with their own start and end, for hours that differ by day. While there is at least one, they are the working hours, and Weekdays, Start and End are kept and not used.'
    );
  });

  it('reads as words in a proposal of the assistant, and as none without rows', () => {
    expect(showValue('schedule.windows', owner)).toBe(ownerWords);
    expect(showValue('schedule.windows', ['Fri 09:00-09:00'])).toBe('Fri 24 hours from 09:00');
    expect(showValue('schedule.windows', [])).toBe('none');
  });
});
