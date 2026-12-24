import { fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import goConfig from '../../../../config.go?raw';
import { helpFor, keysFor, labelFor, sections } from './metadata';
import { goBack, visit } from '../../lib/ui/test-history';
import SettingsPage from './SettingsPage.svelte';

// A time input takes a whole time at once, as a phone's picker gives it.
const setTime = (field: HTMLElement, value: string) => fireEvent.input(field, { target: { value } });

const values = {
  schedule: { days: ['Monday'], start: '22:30', stop_after: '06:00', timezone: 'UTC' },
  budget: { max_retries: 3, retry_minutes: 5, cutoff: '' },
  chains: { max_parallel_chains: 2, pattern: '^(\\d+)([a-z])(.+)$', branch_pattern: 'night/{date}/chain-{chain}' },
  harness: { command: ['claude', '-p', '{prompt}'], extra_args: [], model: '', timeout: '2h', workdir: '/home/night/work' },
  report: { url: '', model: '', token: '••••••••', context_window: 64000, reasoning_effort: '' },
  logs: { level: 'info', keep_days: 30 },
  recurring: { enabled: true, scripts_enabled: true, scan_interval: '5s' },
  folders: { share: 'share', inbox: 'inbox', scheduled: 'scheduled', results: 'results', responses: 'responses', logs: 'logs', schedule_by_name: true },
  server: { bind: '127.0.0.1', port: 8080, username: '', password: '', base_path: '/night' },
  history: { keep_days: 7 }
};

describe('SettingsPage', () => {
  beforeEach(() => vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    if (String(input).includes('/api/sources')) return new Response(JSON.stringify({
      etag: '"sources"', saved_in: '/srv/nightagent/config/nightagent.yaml',
      kinds: [{ name: 'folder', label: 'Shared folder', fields: [] }],
      items: [{ id: 'default', kind: 'folder', name: 'Share', enabled: true, priority: 50, schedule_by_name: false, snapshot: '', read_only: false, timeout: '30s', fields: {}, builtin: true, environment: {}, status: { health: 'unknown', publishing: 0, copies_waiting: 0 } }]
    }), { headers: { 'Content-Type': 'application/json' } });
    if (String(input).includes('/api/test/')) return new Response(JSON.stringify({ result: 'Connected', model: 'qwen', latency_ms: 42 }), { headers: { 'Content-Type': 'application/json' } });
    const body = init?.method === 'PUT' ? JSON.parse(String(init.body)) : {};
    const resultValues = Object.fromEntries(Object.entries(values).map(([group, entries]) => [group, { ...entries, ...body[group] }]));
    return new Response(JSON.stringify({ values: resultValues, environment: {}, harness_presets: [], restart_required: false }), { headers: { 'Content-Type': 'application/json' } });
  })));
  afterEach(() => { vi.unstubAllGlobals(); window.location.hash = ''; });

  it('shows loading and error states', async () => {
    let reject!: (reason: Error) => void;
    vi.mocked(fetch).mockImplementationOnce(() => new Promise((_resolve, no) => { reject = no; }));
    render(SettingsPage);
    expect(screen.getByRole('status')).toHaveTextContent('Loading settings');
    reject(new Error('offline'));
    expect(await screen.findByRole('alert')).toHaveTextContent('offline');
  });

  it('lists every approved section, including History and Sources slots, with no Git section', async () => {
    render(SettingsPage);
    expect(await screen.findByRole('heading', { name: 'Schedule' })).toBeVisible();
    const nav = screen.getByRole('navigation', { name: 'Settings sections' });
    for (const section of ['Schedule', 'Budget & retries', 'Harness', 'Report model', 'Logs', 'Recurring prompts', 'Folders', 'Server', 'History', 'Sources']) {
      expect(nav).toHaveTextContent(section);
    }
    expect(nav).not.toHaveTextContent('Git');
    await userEvent.setup().click(screen.getByRole('tab', { name: 'History' }));
    expect(screen.getByRole('tabpanel')).toHaveTextContent('How long the exact prompts of each run are kept');
    expect(screen.getByLabelText('Keep prompt copies for')).toHaveValue(7);
    await userEvent.setup().click(screen.getByRole('tab', { name: 'Sources' }));
    expect(await screen.findByText('Prompts come from the share only')).toBeVisible();
  });

  it('opens the Report model tab from the Logs Ask settings link', async () => {
    const link = document.createElement('a');
    link.href = '#settings';
    link.className = 'chat-off';
    link.textContent = 'Open the Report model settings';
    document.body.append(link);
    link.click();
    render(SettingsPage);
    const report = await screen.findByRole('tab', { name: 'Report model' });
    expect(report).toHaveAttribute('id', 'tab-report');
    expect(report).toHaveAttribute('aria-selected', 'true');
    expect(screen.getByRole('tabpanel', { name: 'Report model' })).toBeVisible();
    // jsdom follows the link in a later task, which must not reach the next test.
    await waitFor(() => expect(window.location.hash).toBe('#settings'));
    link.remove();
  });

  it('opens on Sources at its address, and leaves that address with the section', async () => {
    const user = userEvent.setup();
    window.location.hash = '#settings/sources';
    render(SettingsPage);
    expect(await screen.findByRole('tab', { name: 'Sources' })).toHaveAttribute('aria-selected', 'true');
    const length = window.history.length;
    await user.click(screen.getByRole('tab', { name: 'Folders' }));
    expect(screen.getByRole('tab', { name: 'Folders' })).toHaveAttribute('aria-selected', 'true');
    expect(window.location.hash).toBe('#settings');
    expect(window.history.length).toBe(length);
  });

  it('goes down to Sources on a phone once its list has its height', async () => {
    const scrolled = vi.fn(() => expect(screen.getByText('Prompts come from the share only')).toBeVisible());
    vi.stubGlobal('matchMedia', () => ({ matches: true }));
    Element.prototype.scrollIntoView = scrolled;
    try {
      window.location.hash = '#settings/sources';
      render(SettingsPage);
      await waitFor(() => expect(scrolled).toHaveBeenCalledOnce());
      expect(scrolled.mock.contexts[0]).toHaveTextContent('Sources');
    } finally { Reflect.deleteProperty(Element.prototype, 'scrollIntoView'); }
  });

  it('follows the address between Settings and Sources without asking about unsaved settings', async () => {
    const user = userEvent.setup();
    window.location.hash = '#settings';
    render(SettingsPage);
    setTime(await screen.findByLabelText('Start'), '22:45');
    for (const [hash, tab] of [['#settings/sources', 'Sources'], ['#settings', 'Schedule']]) {
      const link = document.createElement('a');
      link.href = hash;
      document.body.append(link);
      await user.click(link);
      link.remove();
      await waitFor(() => expect(screen.getByRole('tab', { name: tab })).toHaveAttribute('aria-selected', 'true'));
      expect(screen.queryByRole('alertdialog')).toBeNull();
    }
    expect(screen.getByLabelText('Start')).toHaveValue('22:45');
  });

  it('still asks before a link that leaves Settings', async () => {
    const user = userEvent.setup();
    window.location.hash = '#settings/sources';
    render(SettingsPage);
    await user.click(await screen.findByRole('tab', { name: 'Schedule' }));
    setTime(screen.getByLabelText('Start'), '22:45');
    const link = document.createElement('a');
    link.href = '#runs';
    document.body.append(link);
    await user.click(link);
    link.remove();
    expect(screen.getByRole('alertdialog', { name: 'Discard unsaved settings?' })).toBeVisible();
  });

  it('asks before the Back button drops unsaved settings', async () => {
    const user = userEvent.setup();
    await visit('#logs', '#runs', '#settings');
    render(SettingsPage);
    setTime(await screen.findByLabelText('Start'), '22:45');
    await goBack();
    expect(await screen.findByRole('alertdialog', { name: 'Discard unsaved settings?' })).toBeVisible();
    expect(window.location.hash).toBe('#settings');
    expect(screen.getByLabelText('Start')).toHaveValue('22:45');
    await user.click(screen.getByRole('button', { name: 'Discard and leave' }));
    await waitFor(() => expect(window.location.hash).toBe('#runs'));
    expect(screen.queryByRole('alertdialog')).toBeNull();
    await goBack();
    expect(window.location.hash).toBe('#logs');
  });

  it('has a place for every setting of the service', () => {
    // The API sends the groups and keys of defaults() in config.go.
    const defaults = /func defaults\(\) config \{([\s\S]*?)\n\}/.exec(goConfig)?.[1] ?? '';
    const groups = [...defaults.matchAll(/^\t\t"([a-z]+)":\s*\{(.*)\},$/gm)];
    const settings = Object.fromEntries(groups.map(([, group, keys]) => [group, Object.fromEntries([...keys.matchAll(/"([a-z_]+)":/g)].map(([, key]) => [key, '']))]));
    const known = Object.entries(settings).flatMap(([group, keys]) => Object.keys(keys).map((key) => `${group}.${key}`));
    expect(known).toEqual(expect.arrayContaining(['schedule.days', 'files.max_mb', 'files.max_count', 'server.password']));
    expect(sections.flatMap((section) => keysFor(settings, section.id)).sort()).toEqual(known.sort());
    expect(labelFor('files.max_mb')).toBe('Files of one prompt up to');
    expect(helpFor('files.max_mb')).toMatch(/MiB.*1 to 1024/);
    expect(helpFor('files.max_count')).toMatch(/1 to 10000/);
  });

  it('keeps changes across sections and saves them together from the floating bar', async () => {
    const user = userEvent.setup();
    render(SettingsPage);
    setTime(await screen.findByLabelText('Start'), '21:30');
    await user.click(screen.getByRole('tab', { name: 'Harness' }));
    const model = screen.getByRole('textbox', { name: 'Model' });
    await user.type(model, 'sonnet');
    const bar = screen.getByRole('region', { name: 'Unsaved changes' });
    expect(bar).toHaveTextContent('2 changes');
    await user.click(screen.getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(fetch).toHaveBeenCalledWith(expect.stringContaining('/api/settings'), expect.objectContaining({ method: 'PUT' })));
  });

  it('keeps settings edited while a save is pending against the returned baseline', async () => {
    const user = userEvent.setup();
    let releasePut!: (response: Response) => void;
    let signalPutStarted!: () => void;
    const putStarted = new Promise<void>((resolve) => { signalPutStarted = resolve; });
    const putResponse = new Promise<Response>((resolve) => { releasePut = resolve; });
    vi.mocked(fetch).mockImplementation(async (_input: RequestInfo | URL, init?: RequestInit) => {
      if (init?.method === 'PUT') {
        signalPutStarted();
        return putResponse;
      }
      return new Response(JSON.stringify({ values, environment: {}, harness_presets: [], restart_required: false }), { headers: { 'Content-Type': 'application/json' } });
    });
    render(SettingsPage);
    const start = await screen.findByLabelText('Start');
    setTime(start, '21:30');
    await user.click(within(screen.getByRole('region', { name: 'Unsaved changes' })).getByRole('button', { name: 'Save' }));
    await putStarted;
    setTime(start, '20:30');
    releasePut(new Response(JSON.stringify({
      values: { ...values, schedule: { ...values.schedule, start: '21:30' } },
      environment: {}, harness_presets: [], restart_required: false
    }), { headers: { 'Content-Type': 'application/json' } }));

    expect(await screen.findByText('Settings saved.')).toBeVisible();
    const bar = await screen.findByRole('region', { name: 'Unsaved changes' });
    expect(start).toHaveValue('20:30');
    expect(bar).toHaveTextContent('1 change');
    await user.click(within(bar).getByRole('button', { name: 'Discard' }));
    expect(start).toHaveValue('21:30');
  });

  it('does not let a preset replace environment-locked harness values', async () => {
    vi.mocked(fetch).mockResolvedValue(new Response(JSON.stringify({
      values,
      environment: { 'harness.command': 'NIGHTAGENT_HARNESS_COMMAND' },
      harness_presets: [{ name: 'Local agent', command: ['local-agent', 'run'], resume_command: ['local-agent', 'resume'], resume_args: ['{session}'] }],
      restart_required: false
    }), { headers: { 'Content-Type': 'application/json' } }));
    const user = userEvent.setup();
    render(SettingsPage);
    await user.click(await screen.findByRole('tab', { name: 'Harness' }));
    const command = screen.getByRole('textbox', { name: 'Command' });
    expect(command).toHaveAttribute('readonly');
    expect(command).toHaveValue('claude -p {prompt}');
    await user.click(screen.getByRole('button', { name: 'Local agent' }));

    expect(command).toHaveValue('claude -p {prompt}');
  });

  it('keeps a numeric setting numeric after it is cleared and retyped', async () => {
    const user = userEvent.setup();
    render(SettingsPage);
    await user.click(await screen.findByRole('tab', { name: 'Budget & retries' }));
    const retries = screen.getByRole('spinbutton', { name: 'Max retries' });
    await user.clear(retries);
    await user.type(retries, '1');
    await user.click(within(screen.getByRole('region', { name: 'Unsaved changes' })).getByRole('button', { name: 'Save' }));

    expect(fetch).toHaveBeenLastCalledWith(expect.stringContaining('/api/settings'), expect.objectContaining({
      method: 'PUT', body: JSON.stringify({ budget: { max_retries: 1 } })
    }));
  });

  it('opens help with ARIA, closes it on Escape, and tests saved model settings', async () => {
    const user = userEvent.setup();
    render(SettingsPage);
    await user.click(await screen.findByRole('button', { name: 'About Start' }));
    expect(screen.getByRole('dialog', { name: 'Start' })).toBeVisible();
    await fireEvent.keyDown(window, { key: 'Escape' });
    expect(screen.queryByRole('dialog', { name: 'Start' })).not.toBeInTheDocument();
    await user.click(screen.getByRole('tab', { name: 'Report model' }));
    await user.click(screen.getByRole('button', { name: 'Test connection' }));
    expect(await screen.findByRole('status')).toHaveTextContent(/Connected.*42 ms/);
  });

  it('saves the folder scheduling switch with the approved explanation', async () => {
    const user = userEvent.setup();
    render(SettingsPage);
    await user.click(await screen.findByRole('tab', { name: 'Folders' }));
    const toggle = screen.getByRole('switch', { name: 'Schedule new inbox files by their names' });
    expect(toggle).toHaveAttribute('aria-checked', 'true');
    await user.click(screen.getByRole('button', { name: 'About Schedule new inbox files by their names' }));
    expect(screen.getByRole('dialog', { name: 'Schedule new inbox files by their names' })).toHaveTextContent("On: every start runs the inbox's files, ordered by their names, as before. Off: files only wait until you schedule them on the Prompts page or through the API.");
    await user.click(toggle);
    await user.click(within(screen.getByRole('region', { name: 'Unsaved changes' })).getByRole('button', { name: 'Save' }));
    expect(fetch).toHaveBeenCalledWith(expect.stringContaining('/api/settings'), expect.objectContaining({
      method: 'PUT', body: JSON.stringify({ folders: { schedule_by_name: false } })
    }));
    expect(await screen.findByText('Settings saved.')).toBeVisible();
    expect(toggle).toHaveAttribute('aria-checked', 'false');
    await user.click(toggle);
    expect(toggle).toHaveAttribute('aria-checked', 'true');
    await user.click(within(screen.getByRole('region', { name: 'Unsaved changes' })).getByRole('button', { name: 'Save' }));
    expect(fetch).toHaveBeenLastCalledWith(expect.stringContaining('/api/settings'), expect.objectContaining({
      method: 'PUT', body: JSON.stringify({ folders: { schedule_by_name: true } })
    }));
  });

  describe('Schedule controls', () => {
    const save = (user: ReturnType<typeof userEvent.setup>) => user.click(within(screen.getByRole('region', { name: 'Unsaved changes' })).getByRole('button', { name: 'Save' }));

    it('shows Runs on as weekday chips instead of a JSON text box, with the saved day pressed', async () => {
      render(SettingsPage);
      const group = await screen.findByRole('group', { name: 'Runs on' });
      expect(screen.queryByRole('textbox', { name: 'Runs on' })).toBeNull();
      expect(within(group).getByRole('button', { name: 'Monday' })).toHaveAttribute('aria-pressed', 'true');
      expect(within(group).getByRole('button', { name: 'Sunday' })).toHaveAttribute('aria-pressed', 'false');
      expect(group).toHaveTextContent('Mon');
    });

    it('saves the picked days as full English names in calendar order and marks the page changed', async () => {
      const user = userEvent.setup();
      render(SettingsPage);
      await user.click(await screen.findByRole('button', { name: 'Saturday' }));
      await user.click(screen.getByRole('button', { name: 'Sunday' }));
      expect(screen.getByRole('region', { name: 'Unsaved changes' })).toHaveTextContent('1 change');
      await save(user);
      expect(fetch).toHaveBeenLastCalledWith(expect.stringContaining('/api/settings'), expect.objectContaining({
        method: 'PUT', body: JSON.stringify({ schedule: { days: ['Sunday', 'Monday', 'Saturday'] } })
      }));
    });

    it('is not a change again when the days are put back', async () => {
      const user = userEvent.setup();
      render(SettingsPage);
      await user.click(await screen.findByRole('button', { name: 'Tuesday' }));
      expect(screen.getByRole('region', { name: 'Unsaved changes' })).toBeVisible();
      await user.click(screen.getByRole('button', { name: 'Tuesday' }));
      expect(screen.queryByRole('region', { name: 'Unsaved changes' })).toBeNull();
    });

    it('allows no day at all and saves an empty list', async () => {
      const user = userEvent.setup();
      render(SettingsPage);
      await user.click(await screen.findByRole('button', { name: 'Monday' }));
      expect(screen.getByText('Never: no nightly run')).toBeVisible();
      expect(screen.getByText(/No nightly run will start/)).toBeVisible();
      await save(user);
      expect(fetch).toHaveBeenLastCalledWith(expect.stringContaining('/api/settings'), expect.objectContaining({
        method: 'PUT', body: JSON.stringify({ schedule: { days: [] } })
      }));
    });

    it('fills the days from a quick choice', async () => {
      const user = userEvent.setup();
      render(SettingsPage);
      await user.click(await screen.findByRole('button', { name: 'Sun-Thu' }));
      await save(user);
      expect(fetch).toHaveBeenLastCalledWith(expect.stringContaining('/api/settings'), expect.objectContaining({
        method: 'PUT', body: JSON.stringify({ schedule: { days: ['Sunday', 'Monday', 'Tuesday', 'Wednesday', 'Thursday'] } })
      }));
    });

    it('keeps Runs on read-only when an environment variable sets it', async () => {
      vi.mocked(fetch).mockResolvedValue(new Response(JSON.stringify({
        values, environment: { 'schedule.days': 'NIGHTAGENT_DAYS' }, harness_presets: [], restart_required: false
      }), { headers: { 'Content-Type': 'application/json' } }));
      const user = userEvent.setup();
      render(SettingsPage);
      const chip = await screen.findByRole('button', { name: 'Friday' });
      await user.click(chip);
      await user.click(screen.getByRole('button', { name: 'Every day' }));
      expect(chip).toHaveAttribute('aria-pressed', 'false');
      expect(screen.queryByRole('region', { name: 'Unsaved changes' })).toBeNull();
      expect(screen.getByText('NIGHTAGENT_DAYS')).toBeVisible();
    });

    it('shows +1 for a stop earlier than the start and follows both fields', async () => {
      render(SettingsPage);
      const note = () => document.querySelector('[data-note]');
      const stop = await screen.findByLabelText('Stop after');
      expect(stop).toHaveAttribute('type', 'time');
      expect(stop).toHaveValue('06:00');
      expect(document.querySelector('[data-next-day]')).toHaveTextContent('+1');
      expect(note()).toHaveTextContent('Stops the next day at 06:00 · Runs 7h 30m');
      setTime(stop, '23:30');
      expect(document.querySelector('[data-next-day]')).toBeNull();
      expect(note()).toHaveTextContent('Stops the same day at 23:30 · Runs 1h');
      setTime(screen.getByLabelText('Start'), '23:45');
      expect(document.querySelector('[data-next-day]')).toHaveTextContent('+1');
      setTime(screen.getByLabelText('Start'), '23:30');
      expect(note()).toHaveTextContent('Same minute as Start');
    });

    it('uses real time inputs for Start and Stop after that keep the plain HH:MM value', async () => {
      render(SettingsPage);
      for (const label of ['Start', 'Stop after']) {
        const field = await screen.findByLabelText(label);
        expect(field).toHaveAttribute('type', 'time');
        expect(field).toHaveAttribute('step', '60');
      }
      expect(screen.getByLabelText('Start')).toHaveValue('22:30');
    });

    it('lets Stop after be cleared, says what that means, and saves an empty text', async () => {
      const user = userEvent.setup();
      render(SettingsPage);
      await user.click(await screen.findByRole('button', { name: 'Clear Stop after' }));
      expect(screen.getByLabelText('Stop after')).toHaveValue('');
      expect(document.querySelector('[data-next-day]')).toBeNull();
      expect(document.querySelector('[data-note]')).toHaveTextContent('No stop time is set');
      expect(screen.queryByRole('button', { name: 'Clear Stop after' })).toBeNull();
      await save(user);
      expect(fetch).toHaveBeenLastCalledWith(expect.stringContaining('/api/settings'), expect.objectContaining({
        method: 'PUT', body: JSON.stringify({ schedule: { stop_after: '' } })
      }));
    });

    it('keeps Start and Stop after read-only when the environment sets them', async () => {
      vi.mocked(fetch).mockResolvedValue(new Response(JSON.stringify({
        values, environment: { 'schedule.start': 'NIGHTAGENT_SCHEDULE_START', 'schedule.stop_after': 'NIGHTAGENT_SCHEDULE_STOP_AFTER' }, harness_presets: [], restart_required: false
      }), { headers: { 'Content-Type': 'application/json' } }));
      render(SettingsPage);
      const stop = await screen.findByLabelText('Stop after');
      expect(stop).toHaveAttribute('readonly');
      expect(screen.getByLabelText('Start')).toHaveAttribute('readonly');
      expect(screen.queryByRole('button', { name: 'Clear Stop after' })).toBeNull();
      expect(document.querySelector('[data-next-day]')).toHaveTextContent('+1');
    });

    it('uses the same time input for the cutoff, and may leave it empty', async () => {
      const user = userEvent.setup();
      render(SettingsPage);
      await user.click(await screen.findByRole('tab', { name: 'Budget & retries' }));
      const cutoff = screen.getByLabelText('Cutoff');
      expect(cutoff).toHaveAttribute('type', 'time');
      expect(cutoff).toHaveValue('');
      expect(document.querySelector('[data-note]')).toHaveTextContent('No cutoff is set.');
      setTime(cutoff, '05:00');
      expect(document.querySelector('[data-next-day]')).toHaveTextContent('+1');
      expect(document.querySelector('[data-note]')).toHaveTextContent('Gives up the next day at 05:00');
      await save(user);
      expect(fetch).toHaveBeenLastCalledWith(expect.stringContaining('/api/settings'), expect.objectContaining({
        method: 'PUT', body: JSON.stringify({ budget: { cutoff: '05:00' } })
      }));
    });

    it('saves Stop after as the plain HH:MM text, without the +1', async () => {
      const user = userEvent.setup();
      render(SettingsPage);
      setTime(await screen.findByLabelText('Stop after'), '07:30');
      await save(user);
      expect(fetch).toHaveBeenLastCalledWith(expect.stringContaining('/api/settings'), expect.objectContaining({
        method: 'PUT', body: JSON.stringify({ schedule: { stop_after: '07:30' } })
      }));
    });
  });
});
