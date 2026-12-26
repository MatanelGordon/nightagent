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

// service is a NightAgent whose Simple hours are Sun–Thu 17:00–07:30. elsewhere saves as another tab does.
function service(schedule: Record<string, unknown> = {}, environment: Record<string, string> = {}) {
  const state = {
    values: {
      schedule: { windows: [] as string[], days: sunToThu, start: '17:00', stop_after: '07:30', timezone: 'UTC', ...schedule },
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

const choice = async (name: string) => within(await screen.findByRole('group', { name: 'Hours' })).getByRole('button', { name });
const row = (number: number) => screen.getByRole('group', { name: `Hours ${number}` });
const pressed = (group: HTMLElement) => within(group).queryAllByRole('button', { pressed: true }).map((item) => item.getAttribute('data-day')).filter(Boolean);
const setTime = (group: HTMLElement, name: string, value: string) => fireEvent.input(within(group).getByLabelText(name), { target: { value } });
const bar = () => screen.getByRole('region', { name: 'Unsaved changes' });
const save = () => fireEvent.click(within(bar()).getByRole('button', { name: 'Save' }));
const saved = () => screen.findByText('Settings saved.');
const conflict = () => screen.findByRole('alertdialog', { name: 'These settings changed in another tab or program' });
const simpleFields = () => ['setting-schedule-days', 'setting-schedule-start', 'setting-schedule-stop_after'].map((id) => document.getElementById(id));

beforeEach(() => get(notices).forEach((notice) => dismiss(notice.id)));
afterEach(() => { vi.unstubAllGlobals(); window.location.hash = ''; });

describe('Working hours with rows', () => {
  it('opens on Simple while there are no rows, with the choice above Runs on, Start and Stop after', async () => {
    service();
    render(SettingsPage);
    expect(await choice('Simple')).toHaveAttribute('aria-pressed', 'true');
    expect(await choice('Advanced')).toHaveAttribute('aria-pressed', 'false');
    const [days, start, stop] = simpleFields();
    expect(days).toHaveAttribute('data-key', 'schedule.days');
    expect(start).toHaveValue('17:00');
    expect(stop).toHaveValue('07:30');
    const form = document.querySelector('[data-key="schedule.windows"]') as HTMLElement;
    expect(form.compareDocumentPosition(days as HTMLElement) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    // The form names itself: the label of the setting is for the assistant.
    expect(screen.queryByText('Advanced hours')).toBeNull();
    expect(screen.queryByRole('group', { name: 'Hours 1' })).toBeNull();
    expect(screen.queryByRole('region', { name: 'Unsaved changes' })).toBeNull();
  });

  it('opens on Advanced while there are rows, and hides Runs on, Start and Stop after of Simple', async () => {
    service({ windows: owner });
    render(SettingsPage);
    expect(await choice('Advanced')).toHaveAttribute('aria-pressed', 'true');
    expect(pressed(row(1))).toEqual(sunToThu);
    expect(pressed(row(2))).toEqual(['Friday', 'Saturday']);
    expect(document.querySelector('[data-hours-words]')).toHaveTextContent(ownerWords);
    expect(simpleFields()).toEqual([null, null, null]);
    expect(screen.getByLabelText('Time zone')).toBeVisible();
    expect(screen.queryByRole('region', { name: 'Unsaved changes' })).toBeNull();
  });

  it('saves the rows of the owner as the one changed setting, in three clicks and three times', async () => {
    const user = userEvent.setup();
    const { state } = service();
    render(SettingsPage);
    await user.click(await choice('Advanced'));
    expect(simpleFields()).toEqual([null, null, null]);
    expect(pressed(row(1))).toEqual(sunToThu);
    await setTime(row(1), 'Start', '18:30');
    await user.click(screen.getByRole('button', { name: 'Add hours' }));
    expect(row(2)).toHaveFocus();
    expect(pressed(row(2))).toEqual(['Friday', 'Saturday']);
    await setTime(row(2), 'Start', '00:00');
    await setTime(row(2), 'Stop after', '23:00');
    expect(document.querySelector('[data-hours-words]')).toHaveTextContent(ownerWords);
    expect(bar()).toHaveTextContent('1 change');
    await save();
    await saved();
    expect(state.puts).toEqual([{ body: { schedule: { windows: owner } }, tag: '"1"' }]);
    expect(await choice('Advanced')).toHaveAttribute('aria-pressed', 'true');
    expect(screen.queryByRole('region', { name: 'Unsaved changes' })).toBeNull();
  });

  it('counts no change when Advanced is chosen and Simple again, and Discard goes back to the form in force', async () => {
    const user = userEvent.setup();
    service();
    render(SettingsPage);
    await user.click(await choice('Advanced'));
    expect(bar()).toHaveTextContent('1 change');
    await user.click(await choice('Simple'));
    expect(screen.queryByRole('region', { name: 'Unsaved changes' })).toBeNull();
    expect(simpleFields()[1]).toHaveValue('17:00');
    await user.click(await choice('Advanced'));
    await setTime(row(1), 'Start', '18:30');
    await user.click(within(bar()).getByRole('button', { name: 'Discard' }));
    expect(await choice('Simple')).toHaveAttribute('aria-pressed', 'true');
    expect(simpleFields()[1]).toHaveValue('17:00');
    expect(screen.queryByRole('group', { name: 'Hours 1' })).toBeNull();
  });

  it('removes a row with the focus on Add hours afterwards', async () => {
    const user = userEvent.setup();
    const { state } = service({ windows: owner });
    render(SettingsPage);
    await user.click(within(await screen.findByRole('group', { name: 'Hours 1' })).getByRole('button', { name: 'Remove hours 1' }));
    expect(screen.getByRole('button', { name: 'Add hours' })).toHaveFocus();
    expect(pressed(row(1))).toEqual(['Friday', 'Saturday']);
    await save();
    await saved();
    expect(state.puts.at(-1)?.body).toEqual({ schedule: { windows: ['Fri-Sat 00:00-23:00'] } });
  });

  it('asks which row Simple keeps, and saves Simple with that row and no rows', async () => {
    const user = userEvent.setup();
    const { state } = service({ windows: owner });
    render(SettingsPage);
    await user.click(await choice('Simple'));
    const dialog = screen.getByRole('alertdialog', { name: 'Switch to Simple?' });
    expect(dialog.querySelector('[data-lost]')).toHaveTextContent('Removed when you save: Fri–Sat 00:00–23:00.');
    await user.click(within(dialog).getByRole('button', { name: 'Stay in Advanced' }));
    expect(screen.queryByRole('region', { name: 'Unsaved changes' })).toBeNull();
    expect(await choice('Advanced')).toHaveAttribute('aria-pressed', 'true');

    await user.click(await choice('Simple'));
    await user.click(within(screen.getByRole('alertdialog', { name: 'Switch to Simple?' })).getByRole('button', { name: 'Switch to Simple' }));
    expect(await choice('Simple')).toHaveAttribute('aria-pressed', 'true');
    const [days, start, stop] = simpleFields();
    expect(pressed(days as HTMLElement)).toEqual(sunToThu);
    expect(start).toHaveValue('18:30');
    expect(stop).toHaveValue('07:30');
    expect(bar()).toHaveTextContent('2 changes');
    await save();
    await saved();
    expect(state.puts).toEqual([{ body: { schedule: { windows: [], start: '18:30' } }, tag: '"1"' }]);
    // Discard had brought every row back until Save was pressed; now Simple is in force.
    expect(await choice('Simple')).toHaveAttribute('aria-pressed', 'true');
  });

  it('puts what Save refuses at its row as a sentence, with the focus on the form', async () => {
    const user = userEvent.setup();
    const { state } = service({ windows: owner });
    state.refuse = 'schedule.windows: row 2: pick at least one day';
    render(SettingsPage);
    const second = await screen.findByRole('group', { name: 'Hours 2' });
    await user.click(within(second).getByRole('button', { name: 'Friday' }));
    await user.click(within(second).getByRole('button', { name: 'Saturday' }));
    await save();
    const alert = await screen.findByRole('alert');
    expect(alert).toHaveTextContent(/^Pick at least one day\.$/);
    expect(row(2)).toContainElement(alert);
    expect(row(2)).toHaveAttribute('aria-invalid', 'true');
    expect(document.querySelector('[data-key="schedule.windows"]')).toHaveFocus();
    expect(document.body).not.toHaveTextContent('schedule.windows: row 2');
    expect(state.puts).toEqual([{ body: { schedule: { windows: ['Sun-Thu 18:30-07:30', ' 00:00-23:00'] } }, tag: '"1"' }]);
    expect(bar()).toHaveTextContent('1 change');
    // The next edit of the rows takes the sentence away.
    await user.click(within(row(2)).getByRole('button', { name: 'Friday' }));
    expect(screen.queryByRole('alert')).toBeNull();
    expect(row(2)).not.toHaveAttribute('aria-invalid');
  });

  it('says so in a notice when Save refuses a setting of Simple that Advanced does not show', async () => {
    const { state } = service();
    state.refuse = 'schedule.start: use a 24-hour time such as 17:00';
    render(SettingsPage);
    await fireEvent.input(await screen.findByLabelText('Start'), { target: { value: '' } });
    await userEvent.setup().click(await choice('Advanced'));
    await save();
    await waitFor(() => expect(get(notices).find(({ key }) => key === 'action:settings-save')).toMatchObject({
      tone: 'error', text: 'The settings were not saved. Try again.', detail: state.refuse
    }));
    expect(state.puts.at(-1)?.body).toEqual({ schedule: { windows: ['Sun-Thu -07:30'] } });
  });

  it('neither counts nor sends what Simple left unsaved while rows count, and has it again in Simple', async () => {
    const user = userEvent.setup();
    const { state } = service();
    render(SettingsPage);
    await fireEvent.input(await screen.findByLabelText('Start'), { target: { value: '' } });
    await user.click(await choice('Advanced'));
    expect(bar()).toHaveTextContent('1 change');
    await user.click(await choice('Simple'));
    expect(simpleFields()[1]).toHaveValue('');
    expect(bar()).toHaveTextContent('1 change');
    await user.click(await choice('Advanced'));
    await setTime(row(1), 'Start', '18:30');
    expect(bar()).toHaveTextContent('1 change');
    await save();
    await saved();
    expect(state.puts).toEqual([{ body: { schedule: { windows: ['Sun-Thu 18:30-07:30'] } }, tag: '"1"' }]);
    expect(screen.queryByRole('region', { name: 'Unsaved changes' })).toBeNull();
    // Simple takes the row that was saved, not the Start that waited.
    await user.click(await choice('Simple'));
    expect(simpleFields()[1]).toHaveValue('18:30');
  });

  it('locks both choices when the environment holds the hours, and says which variable', async () => {
    const user = userEvent.setup();
    service({}, { 'schedule.windows': 'NIGHTAGENT_SCHEDULE_DAYS', 'schedule.days': 'NIGHTAGENT_SCHEDULE_DAYS' });
    render(SettingsPage);
    expect(await choice('Simple')).toBeDisabled();
    expect(await choice('Advanced')).toBeDisabled();
    expect(await choice('Simple')).toHaveAttribute('aria-pressed', 'true');
    const form = document.querySelector('[data-key="schedule.windows"]') as HTMLElement;
    expect(form.parentElement).toHaveTextContent('Set by NIGHTAGENT_SCHEDULE_DAYS');
    await user.click(await choice('Advanced'));
    expect(screen.queryByRole('group', { name: 'Hours 1' })).toBeNull();
    expect(screen.queryByRole('region', { name: 'Unsaved changes' })).toBeNull();
  });

  it('shows rows that the environment sets, and lets nothing of them change', async () => {
    service({ windows: owner }, { 'schedule.windows': 'NIGHTAGENT_SCHEDULE_WINDOWS' });
    render(SettingsPage);
    expect(await choice('Advanced')).toBeDisabled();
    expect(pressed(row(1))).toEqual(sunToThu);
    expect(within(row(1)).getByLabelText('Start')).toHaveAttribute('readonly');
    expect(screen.queryByRole('button', { name: 'Add hours' })).toBeNull();
    expect(screen.queryByRole('button', { name: /^Remove hours/ })).toBeNull();
    expect(screen.getByText('NIGHTAGENT_SCHEDULE_WINDOWS')).toBeVisible();
  });

  it('puts all four settings back with Keep the saved hours, when prompts wait and the change leaves no hours', async () => {
    const user = userEvent.setup();
    const { state } = service({ windows: ['Sun-Thu 18:30-07:30'], days: [] });
    state.queued = ['one.md'];
    render(SettingsPage);
    await user.click(await choice('Simple'));
    expect(bar()).toHaveTextContent('3 changes');
    for (const name of sunToThu) await user.click(screen.getByRole('button', { name }));
    expect(bar()).toHaveTextContent('2 changes');
    await save();
    const dialog = await screen.findByRole('alertdialog', { name: 'Save without a weekday?' });
    expect(within(dialog).queryByRole('button', { name: 'Keep the weekdays' })).toBeNull();
    await user.click(within(dialog).getByRole('button', { name: 'Keep the saved hours' }));
    expect(await choice('Advanced')).toHaveAttribute('aria-pressed', 'true');
    expect(pressed(row(1))).toEqual(sunToThu);
    expect(screen.queryByRole('region', { name: 'Unsaved changes' })).toBeNull();
    expect(state.values.schedule.windows).toEqual(['Sun-Thu 18:30-07:30']);
  });

  it('keeps an edit of Start with Keep the weekdays while Simple is in force', async () => {
    const user = userEvent.setup();
    const { state } = service();
    state.queued = ['one.md'];
    render(SettingsPage);
    await fireEvent.input(await screen.findByLabelText('Start'), { target: { value: '21:00' } });
    for (const name of sunToThu) await user.click(screen.getByRole('button', { name }));
    await save();
    await user.click(within(await screen.findByRole('alertdialog', { name: 'Save without a weekday?' })).getByRole('button', { name: 'Keep the weekdays' }));
    expect(pressed(simpleFields()[0] as HTMLElement)).toEqual(sunToThu);
    expect(simpleFields()[1]).toHaveValue('21:00');
    expect(await choice('Simple')).toHaveAttribute('aria-pressed', 'true');
    expect(bar()).toHaveTextContent('1 change');
  });

  it('asks about the working hours as one, and says them in words: Simple as its row, its times also without a weekday', async () => {
    const user = userEvent.setup();
    const { elsewhere, state } = service({ windows: owner });
    render(SettingsPage);
    await user.click(within(await screen.findByRole('group', { name: 'Hours 1' })).getByRole('button', { name: 'Remove hours 1' }));
    elsewhere({ schedule: { windows: [], days: [] } });
    await save();
    expect(within(await conflict()).getByRole('listitem')).toHaveTextContent('Working hours Latest No weekday, 17:00–07:30 Mine Fri–Sat 00:00–23:00');
    await user.keyboard('{Escape}');
    elsewhere({ schedule: { days: sunToThu } });
    await save();
    const dialog = await conflict();
    expect(within(dialog).getByRole('listitem')).toHaveTextContent('Working hours Latest Sun–Thu 17:00–07:30 Mine Fri–Sat 00:00–23:00');
    await user.click(within(dialog).getByRole('button', { name: 'Use the latest version' }));
    expect(await choice('Simple')).toHaveAttribute('aria-pressed', 'true');
    expect(simpleFields()[1]).toHaveValue('17:00');
    expect(state.puts).toHaveLength(2);
  });

  // Two tabs read the rows of the owner. The other one went to Simple with the first row and saved; this one
  // goes to Simple with the second row.
  async function secondRowAfterFirst() {
    const user = userEvent.setup();
    const { elsewhere, state } = service({ windows: owner });
    render(SettingsPage);
    await user.click(await choice('Simple'));
    const question = screen.getByRole('alertdialog', { name: 'Switch to Simple?' });
    await user.click(within(question).getByRole('radio', { name: 'Fri–Sat 00:00–23:00' }));
    await user.click(within(question).getByRole('button', { name: 'Switch to Simple' }));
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
    const [days, start, stop] = simpleFields();
    expect(pressed(days as HTMLElement)).toEqual(sunToThu);
    expect(start).toHaveValue('18:30');
    expect(stop).toHaveValue('07:30');
    expect(screen.queryByRole('region', { name: 'Unsaved changes' })).toBeNull();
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
    await fireEvent.input(await screen.findByLabelText('Stop after'), { target: { value: '08:00' } });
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
    expect(labelFor('schedule.windows')).toBe('Advanced hours');
    expect(describeFor('schedule.windows')).toBe(
      'Advanced hours. Rows of days with their own start and stop. While there is at least one, they are the working hours, and Runs on, Start and Stop after are kept and not used.'
    );
  });

  it('reads as words in a proposal of the assistant, and as none without rows', () => {
    expect(showValue('schedule.windows', owner)).toBe(ownerWords);
    expect(showValue('schedule.windows', ['Fri 09:00-09:00'])).toBe('Fri 24 hours from 09:00');
    expect(showValue('schedule.windows', [])).toBe('none');
  });
});
