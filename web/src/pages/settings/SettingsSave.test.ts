import { fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { get } from 'svelte/store';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { dismiss, notices } from '../../lib/notices';
import NoticeHost from '../../lib/notices/NoticeHost.svelte';
import type { SettingsValues } from './metadata';
import SettingsPage from './SettingsPage.svelte';

const mask = '••••••••';
const json = (body: unknown, status = 200) => Response.json(body, { status });

// service is a NightAgent that keeps its settings, their tag and its queue. elsewhere saves as another tab does.
function service(queued: string[] = []) {
  const state = {
    values: {
      schedule: { windows: [], days: ['Monday'], start: '22:30', stop_after: '06:00' },
      budget: { max_retries: 3 },
      server: { username: 'night', password: mask }
    } as SettingsValues,
    tag: 1,
    queued,
    start: { ok: true } as { ok: boolean; code?: string },
    respond: {} as Record<string, () => Response>,
    beforePut: () => undefined as void,
    calls: [] as Array<{ call: string; body: unknown; tag: string | null }>
  };
  const elsewhere = (changes: SettingsValues) => {
    state.values = Object.fromEntries(Object.entries(state.values).map(([group, items]) => [group, { ...items, ...changes[group] }]));
    state.tag += 1;
  };
  const settings = () => json({ values: state.values, etag: `"${state.tag}"`, environment: {}, harness_presets: [], restart_required: false });
  const queue = () => ({
    revision: `queue-${state.queued.length}`, chains: [], by_name: { source: '', waiting: 0 }, issue: null,
    entries: state.queued.map((name) => ({ id: name, name }))
  });
  vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const call = `${init?.method ?? 'GET'} ${new URL(String(input)).pathname.replace('/api/', '')}`;
    const tag = new Headers(init?.headers).get('If-Match');
    const body = init?.body ? JSON.parse(String(init.body)) : undefined;
    state.calls.push({ call, body, tag });
    if (state.respond[call]) return state.respond[call]();
    switch (call) {
      case 'GET settings': return settings();
      case 'PUT settings':
        state.beforePut();
        if (tag !== `"${state.tag}"`) return json({ error: 'The settings changed elsewhere.', code: 'settings_changed' }, 412);
        if (body.schedule?.days?.length === 0 && Array.isArray(state.values.schedule.days) && state.values.schedule.days.length && state.queued.length) {
          return json({ error: 'Prompts are waiting.', code: 'queue_waiting' }, 409);
        }
        elsewhere(body);
        return settings();
      case 'GET status': return json({ start: state.start });
      case 'GET queue': return json(queue());
      case 'POST runs':
        state.queued = [];
        return json({ id: '2026-12-25_0100' }, 201);
      case 'POST queue/drafts': {
        const drafts = state.queued.map((name) => ({ source: '', name }));
        state.queued = [];
        return json({ drafts, queue: queue() });
      }
      default: return json({ error: `unexpected ${call}` }, 404);
    }
  }));
  const sent = (call: string) => state.calls.filter((item) => item.call === call);
  return { state, elsewhere, sent, puts: () => sent('PUT settings') };
}

const field = (name: string) => screen.findByLabelText(name);
const weekday = (name: string) => screen.findByRole('button', { name });
const openTab = async (name: string) => userEvent.setup().click(await screen.findByRole('tab', { name }));
const type = async (name: string, value: string) => fireEvent.input(await field(name), { target: { value } });
const save = () => fireEvent.click(within(screen.getByRole('region', { name: 'Unsaved changes' })).getByRole('button', { name: 'Save' }));
const press = (dialog: HTMLElement, name: string) => userEvent.setup().click(within(dialog).getByRole('button', { name }));
const saved = () => screen.findByText('Settings saved.');
const notSaved = () => waitFor(() => {
  const notice = get(notices).find(({ key }) => key === 'action:settings-save');
  expect(notice).toMatchObject({ tone: 'error', text: 'The settings were not saved. Try again.' });
  return notice;
});

beforeEach(() => get(notices).forEach((notice) => dismiss(notice.id)));
afterEach(() => { vi.unstubAllGlobals(); window.location.hash = ''; });

describe('Settings saved in two tabs', () => {
  const conflict = () => screen.findByRole('alertdialog', { name: 'These settings changed in another tab or program' });

  it('raises notices while the Save bar is present and follows its height', async () => {
    service();
    let resize!: (height: number) => void;
    vi.stubGlobal('ResizeObserver', class {
      constructor(private update: () => void) {}
      observe(node: HTMLElement) {
        if (node.getAttribute('aria-label') !== 'Save settings') return;
        resize = (height) => {
          Object.defineProperty(node, 'offsetHeight', { configurable: true, value: height });
          this.update();
        };
      }
      disconnect() {}
    });
    render(NoticeHost);
    render(SettingsPage);
    const host = screen.getByRole('region', { name: 'Notices' });
    expect(host).toHaveClass('mb-[var(--notice-lift)]');
    const lift = () => host.style.getPropertyValue('--notice-lift');
    expect(lift()).toBe('0px');
    await type('Start', '21:00');
    resize(62);
    await waitFor(() => expect(lift()).toBe('78px'));
    resize(50);
    await waitFor(() => expect(lift()).toBe('66px'));
    // The bar stays after the save, so the notices stay above it.
    await save();
    await saved();
    expect(lift()).toBe('66px');
  });

  it('sends the tag it read and only the changed settings, and goes on with the new tag', async () => {
    const { puts } = service();
    render(SettingsPage);
    await type('Start', '21:00');
    await save();
    await saved();
    await type('Start', '20:00');
    await save();
    await waitFor(() => expect(puts()).toHaveLength(2));
    expect(puts()).toMatchObject([
      { body: { schedule: { start: '21:00' } }, tag: '"1"' },
      { body: { schedule: { start: '20:00' } }, tag: '"2"' }
    ]);
  });

  it('saves again by itself when other settings changed elsewhere', async () => {
    const { elsewhere, puts, state } = service();
    render(SettingsPage);
    await type('Start', '21:00');
    elsewhere({ budget: { max_retries: 4 } });
    await save();
    await saved();
    expect(puts().map(({ tag }) => tag)).toEqual(['"1"', '"2"']);
    expect(state.values).toMatchObject({ schedule: { start: '21:00' }, budget: { max_retries: 4 } });
    await openTab('Budget & retries');
    expect(await field('Max retries')).toHaveValue(4);
    expect(screen.queryByRole('alertdialog')).toBeNull();
  });

  it('keeps an edit restored during a retry that omitted it', async () => {
    const { state, elsewhere, puts } = service();
    render(SettingsPage);
    await type('Start', '21:00');
    await type('End', '04:00');
    const start = await field('Start');
    elsewhere({ budget: { max_retries: 4 } });
    state.beforePut = () => { void fireEvent.input(start, { target: { value: puts().length === 1 ? '20:00' : '21:00' } }); };
    await save();
    await saved();
    expect(puts()[1].body).toEqual({ schedule: { stop_after: '04:00' } });
    expect(start).toHaveValue('21:00');
    expect(screen.getByRole('region', { name: 'Unsaved changes' })).toHaveTextContent('1 change');
    await save();
    await waitFor(() => expect(puts()[2].body).toEqual({ schedule: { start: '21:00' } }));
  });

  it('does not ask when the other tab saved the same value', async () => {
    const { elsewhere, puts } = service();
    render(SettingsPage);
    await type('Start', '21:00');
    elsewhere({ schedule: { start: '21:00' } });
    await save();
    await saved();
    expect(puts()).toHaveLength(2);
  });

  it('saves again only once, and keeps the changes for the next try', async () => {
    const { elsewhere, puts, state } = service();
    render(SettingsPage);
    await type('Start', '21:00');
    state.beforePut = () => elsewhere({ budget: { max_retries: state.tag } });
    await save();
    await notSaved();
    expect(puts()).toHaveLength(2);
    expect(await field('Start')).toHaveValue('21:00');
    state.beforePut = () => undefined;
    await save();
    await saved();
    expect(state.values.schedule.start).toBe('21:00');
  });

  it('shows both values and saves nothing until one is chosen; Keep mine saves mine', async () => {
    const { elsewhere, puts, state } = service();
    render(SettingsPage);
    await type('Start', '21:00');
    await fireEvent.click(await weekday('Monday'));
    await fireEvent.click(await weekday('Friday'));
    await type('End', '');
    await openTab('Budget & retries');
    await type('Max retries', '5');
    await openTab('Server');
    await type('User name', '');
    elsewhere({ schedule: { start: '20:00', days: ['Monday', 'Sunday'], stop_after: '05:00' }, budget: { max_retries: 4 }, server: { username: 'owl' } });
    await save();
    const dialog = await conflict();
    // The four settings of the working hours are one question; every other setting has its own.
    const [hours, retries, user] = within(dialog).getAllByRole('listitem');
    expect(hours).toHaveTextContent('Working hours Latest Sun–Mon 20:00–05:00 Mine Fri 24 hours from 21:00');
    expect(retries).toHaveTextContent('Max retries Latest 4 Mine 5');
    expect(user).toHaveTextContent('User name Latest owl Mine Empty');
    expect(puts()).toHaveLength(1);

    await press(dialog, 'Keep mine');
    await saved();
    expect(puts().at(-1)).toMatchObject({ body: { schedule: { start: '21:00', days: ['Friday'], stop_after: '21:00' }, budget: { max_retries: 5 }, server: { username: '' } }, tag: '"2"' });
    expect(state.values).toMatchObject({ schedule: { start: '21:00', days: ['Friday'], stop_after: '21:00' }, budget: { max_retries: 5 }, server: { username: '' } });
    expect(screen.queryByRole('alertdialog')).toBeNull();
  });

  it('shows conflicts in fields edited while the save was in flight', async () => {
    const { state, elsewhere, puts } = service();
    render(SettingsPage);
    await type('Start', '21:00');
    const stop = await field('End');
    elsewhere({ schedule: { start: '20:00', stop_after: '05:00' } });
    state.beforePut = () => { void fireEvent.input(stop, { target: { value: '04:00' } }); };
    await save();
    const dialog = await conflict();
    expect(dialog).toHaveTextContent('Working hours Latest Mon 20:00–05:00 Mine Mon 21:00–04:00');
    expect(puts()).toHaveLength(1);
    await press(dialog, 'Keep mine');
    await saved();
    expect(state.values.schedule.stop_after).toBe('04:00');
  });

  it('never retries a stale edit after the draft has caught up with the other tab', async () => {
    const { state, elsewhere, puts } = service();
    render(SettingsPage);
    await type('Start', '21:00');
    const start = await field('Start');
    elsewhere({ schedule: { start: '20:00' } });
    state.beforePut = () => { void fireEvent.input(start, { target: { value: '20:00' } }); };
    await save();
    expect(await screen.findByText('The form shows the latest settings. Nothing was saved.')).toBeVisible();
    expect(screen.queryByRole('region', { name: 'Unsaved changes' })).toBeNull();
    expect(state.values.schedule.start).toBe('20:00');
    expect(puts()).toHaveLength(1);
  });

  it('Use the latest version drops only the settings in question and saves the rest', async () => {
    const { elsewhere, puts, state } = service();
    render(SettingsPage);
    await type('Start', '21:00');
    await openTab('Budget & retries');
    await type('Max retries', '5');
    elsewhere({ schedule: { start: '20:00' } });
    await save();
    const dialog = await conflict();
    expect(dialog).not.toHaveTextContent('Max retries');
    await press(dialog, 'Use the latest version');
    await saved();
    expect(puts().at(-1)).toEqual(expect.objectContaining({ body: { budget: { max_retries: 5 } }, tag: '"2"' }));
    expect(state.values).toMatchObject({ schedule: { start: '20:00' }, budget: { max_retries: 5 } });
    await openTab('Working hours');
    expect(await field('Start')).toHaveValue('20:00');
  });

  it('Use the latest version saves nothing when nothing else was changed', async () => {
    const { elsewhere, puts } = service();
    render(SettingsPage);
    await type('Start', '21:00');
    elsewhere({ schedule: { start: '20:00' } });
    await save();
    await press(await conflict(), 'Use the latest version');
    expect(await screen.findByText('The form shows the latest settings. Nothing was saved.')).toBeVisible();
    expect(await field('Start')).toHaveValue('20:00');
    expect(screen.queryByRole('region', { name: 'Unsaved changes' })).toBeNull();
    expect(puts()).toHaveLength(1);
  });

  it('Escape saves nothing and changes nothing, and the next save asks again', async () => {
    const { elsewhere, puts } = service();
    render(SettingsPage);
    await type('Start', '21:00');
    elsewhere({ schedule: { start: '20:00' } });
    await save();
    await conflict();
    await userEvent.setup().keyboard('{Escape}');
    expect(screen.queryByRole('alertdialog')).toBeNull();
    expect(await field('Start')).toHaveValue('21:00');
    await save();
    await conflict();
    expect(puts()).toHaveLength(2);
  });

  it('asks about a password without showing it or its mask', async () => {
    const { elsewhere, puts } = service();
    render(SettingsPage);
    await userEvent.setup().click(await screen.findByRole('tab', { name: 'Server' }));
    await type('Password', 'my-new-password');
    // The other tab saved another password; the page reads the same mask again.
    elsewhere({ server: { password: mask } });
    await save();
    const dialog = await conflict();
    expect(dialog).toHaveTextContent('Password This value is hidden. It may have changed there too.');
    expect(document.body.innerHTML).not.toContain('my-new-password');
    expect(dialog.innerHTML).not.toContain('•');
    expect(puts()).toHaveLength(1);
  });

  it('says that nothing was saved yet when the value was changed again during a save that another tab crossed', async () => {
    const { elsewhere, puts, state } = service();
    render(SettingsPage);
    await type('Start', '21:00');
    const start = await field('Start');
    state.beforePut = () => {
      elsewhere({ budget: { max_retries: 4 } });
      void fireEvent.input(start, { target: { value: '21:30' } });
    };
    await save();
    expect(await screen.findByText('Nothing was saved yet: press Save again.')).toBeVisible();
    expect(screen.queryByText('Settings saved.')).toBeNull();
    expect(screen.getByRole('region', { name: 'Unsaved changes' })).toBeVisible();
    expect(start).toHaveValue('21:30');
    expect(puts()).toHaveLength(1);
    expect(state.values.schedule.start).toBe('22:30');
  });

  it('says so in a notice when the page was left before the question', async () => {
    const { elsewhere, puts, state } = service();
    const view = render(SettingsPage);
    await type('Start', '21:00');
    elsewhere({ schedule: { start: '20:00' } });
    state.beforePut = () => view.unmount();
    await save();
    await notSaved();
    expect(puts()).toHaveLength(1);
  });
});

describe('Settings without a weekday', () => {
  const question = () => screen.findByRole('alertdialog', { name: 'Save without a weekday?' });

  async function removeWeekdays() {
    render(SettingsPage);
    await type('Start', '21:00');
    await fireEvent.click(await weekday('Monday'));
    await save();
  }

  it.each([1, 2])('asks if a prompt arrives at PUT number %i', async (attempt) => {
    const { state, elsewhere, puts, sent } = service();
    state.beforePut = () => {
      if (puts().length === attempt) state.queued = ['one.md'];
      else elsewhere({ budget: { max_retries: 4 } });
    };
    await removeWeekdays();
    await question();
    expect(puts()).toHaveLength(attempt);
    expect(sent('GET queue')).toHaveLength(1);
    expect(state.values.schedule.days).toEqual(['Monday']);
  });

  it('checks the saved version and asks about waiting prompts for an assistant edit', async () => {
    const { state, puts } = service(['one.md']);
    state.respond['GET settings/assist'] = () => json({ ready: true });
    state.respond['POST settings/assist'] = () => json({ changes: [{ key: 'schedule.days', value: [] }] });
    const user = userEvent.setup();
    render(SettingsPage);
    await user.click(await screen.findByText('Settings assistant', { selector: 'summary span span' }));
    await user.type(screen.getByLabelText('What should the settings do?'), 'Clear all weekdays');
    await user.click(screen.getByRole('button', { name: 'Generate' }));
    await user.click(await screen.findByRole('button', { name: 'Apply to form (1)' }));
    expect(await weekday('Monday')).toHaveAttribute('aria-pressed', 'false');
    expect(puts()).toHaveLength(0);
    await save();
    await question();
    expect(puts()).toMatchObject([{ tag: '"1"', body: { schedule: { days: [] } } }]);
  });

  it('saves at once when nothing is queued', async () => {
    const { puts, sent } = service();
    await removeWeekdays();
    await saved();
    expect(sent('GET queue')).toHaveLength(0);
    expect(puts()).toMatchObject([{ body: { schedule: { start: '21:00', days: [] } } }]);
  });

  it('reads no queue for a save that leaves the weekdays as they are', async () => {
    const { sent } = service(['one.md']);
    render(SettingsPage);
    await type('Start', '21:00');
    await save();
    await saved();
    expect(sent('GET queue')).toHaveLength(0);
  });

  it('asks before prompts of the queue are left behind, also from another section', async () => {
    const { puts } = service(['one.md', 'two.md', 'three.md']);
    render(SettingsPage);
    await fireEvent.click(await weekday('Monday'));
    await userEvent.setup().click(screen.getByRole('tab', { name: 'Server' }));
    await save();
    const dialog = await question();
    expect(dialog).toHaveTextContent('3 prompts are waiting and nothing will run them. Without a weekday there are no working hours.');
    expect(within(dialog).getAllByRole('button').map((button) => button.textContent?.trim())).toEqual(['Run now', 'Keep the weekdays', 'Move to drafts', 'Cancel']);
    expect(screen.getByRole('tab', { name: 'Working hours' })).toHaveAttribute('aria-selected', 'true');
    expect(puts()).toHaveLength(1);
  });

  it.each([
    ['Run now', 'POST runs', null],
    ['Move to drafts', 'POST queue/drafts', '"queue-1"']
  ])('%s acts first and then saves', async (name, call, tag) => {
    const { state } = service(['one.md']);
    await removeWeekdays();
    await press(await question(), name);
    await saved();
    // The log of what the page showed is sent a moment later, so that of an earlier test can come in here.
    const writes = state.calls.filter((item) => !item.call.startsWith('GET') && item.call !== 'POST logs/ui');
    expect(writes).toMatchObject([{ call: 'PUT settings' }, { call, body: {}, tag }, { call: 'PUT settings', body: { schedule: { start: '21:00', days: [] } } }]);
    expect(screen.queryByRole('alertdialog')).toBeNull();
  });

  it.each([
    ['Run now', 'POST runs', { error: 'busy', code: 'start_busy' }, 'NightAgent is still collecting prompts. Try again in a moment.'],
    ['Move to drafts', 'POST queue/drafts', { error: 'The Inbox is read only.', code: 'read_only' }, 'Nothing was moved. The Inbox is read only.']
  ])('saves nothing and says why in the dialog when %s fails', async (name, call, answer, reason) => {
    const { state, puts } = service(['one.md']);
    state.respond[call] = () => json(answer, 409);
    await removeWeekdays();
    const dialog = await question();
    await press(dialog, name);
    expect(await within(dialog).findByText(reason)).toBeVisible();
    expect(get(notices)).toEqual([]);
    expect(puts()).toHaveLength(1);
  });

  it('asks about the lost order of several prompts before it moves them, and then saves', async () => {
    const { sent, puts } = service(['one.md', 'two.md']);
    await removeWeekdays();
    await press(await question(), 'Move to drafts');
    const order = screen.getByRole('alertdialog', { name: 'Move 2 prompts to drafts?' });
    expect(order).toHaveTextContent('Move 2 prompts to drafts?');
    expect(order).toHaveTextContent('The order between prompts is lost.');
    expect(sent('POST queue/drafts')).toHaveLength(0);
    await press(order, 'Move prompts');
    await saved();
    expect(sent('POST queue/drafts')).toHaveLength(1);
    expect(puts()).toHaveLength(2);
  });

  it('disables Run now with the reason while a run is in progress', async () => {
    const { state } = service(['one.md']);
    state.start = { ok: false, code: 'run_active' };
    await removeWeekdays();
    const dialog = await question();
    expect(within(dialog).getByRole('button', { name: 'Run now' })).toBeDisabled();
    expect(within(dialog).getByText('A run is in progress')).toBeVisible();
    expect(within(dialog).getByRole('button', { name: 'Move to drafts' })).toBeEnabled();
  });

  it('Keep the weekdays puts them back and keeps the other changes in the form', async () => {
    const { puts } = service(['one.md']);
    await removeWeekdays();
    await press(await question(), 'Keep the weekdays');
    expect(screen.queryByRole('alertdialog')).toBeNull();
    expect(await weekday('Monday')).toHaveAttribute('aria-pressed', 'true');
    expect(await field('Start')).toHaveValue('21:00');
    expect(screen.getByRole('region', { name: 'Unsaved changes' })).toHaveTextContent('1 change');
    expect(puts()).toHaveLength(1);
  });

  it.each(['Escape', 'Cancel'])('%s saves nothing and leaves the form as it is', async (way) => {
    const { puts } = service(['one.md']);
    await removeWeekdays();
    const dialog = await question();
    expect(within(dialog).getByRole('button', { name: 'Cancel' })).toHaveFocus();
    if (way === 'Escape') await userEvent.setup().keyboard('{Escape}');
    else await press(dialog, 'Cancel');
    expect(screen.queryByRole('alertdialog')).toBeNull();
    expect(await weekday('Monday')).toHaveAttribute('aria-pressed', 'false');
    expect(screen.getByRole('region', { name: 'Unsaved changes' })).toHaveTextContent('2 changes');
    expect(puts()).toHaveLength(1);
  });

  it.each(['GET status', 'GET queue'])('stops with a notice when %s fails', async (call) => {
    const { state, puts } = service(['one.md']);
    state.respond[call] = () => new Response('Bad Gateway', { status: 502 });
    await removeWeekdays();
    expect(await notSaved()).toMatchObject({ detail: 'NightAgent could not read whether prompts are waiting.' });
    expect(puts()).toHaveLength(1);
    expect(screen.queryByRole('alertdialog')).toBeNull();
  });
});
