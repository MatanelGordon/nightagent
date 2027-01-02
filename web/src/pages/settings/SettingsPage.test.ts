import { fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { get } from 'svelte/store';
import goConfig from '../../../../config.go?raw';
import { dismiss, notices } from '../../lib/notices';
import { foldersView } from './folders/folder-test-data';
import { describeFor, helpFor, keysFor, labelFor, sections } from './metadata';
import { goBack, visit } from '../../lib/ui/test-history';
import SettingsPage from './SettingsPage.svelte';

// A whole time at once, as somebody pastes it.
const setTime = (field: HTMLElement, value: string) => fireEvent.input(field, { target: { value } });

const assistInfo = { ready: true, model: 'qwen3', host: 'models.internal', default_prompt: 'Shipped instructions.', request_chars: 2000, prompt_chars: 20000, reply: 4096 };
let assistAnswer: Record<string, unknown> = { changes: [], rejected: [], note: '' };

const values = {
  schedule: { windows: [], days: ['Monday'], start: '22:30', stop_after: '06:00', timezone: 'UTC' },
  budget: { max_retries: 3, retry_minutes: 5, cutoff: '' },
  chains: { max_parallel_chains: 2, pattern: '^(\\d+)([a-z])(.+)$', branch_pattern: 'night/{date}/chain-{chain}' },
  harness: { command: ['claude', '-p', '{prompt}'], extra_args: [], model: '', timeout: '2 h', workdir: '/home/night/work' },
  report: { url: '', model: '', token: '••••••••', context_window: 64000, reasoning_effort: '', reserved_output: 4096, temperature: 0.2, request_timeout: '2 m', chars_per_token: 3, retry_interval: '1 m', parallel: 2, map_template: 'map.txt', reduce_template: 'reduce.txt', final_template: 'final.txt', html_template: 'report.html' },
  logs: { level: 'info', keep_days: 30 },
  recurring: { enabled: true, scripts_enabled: true, scan_interval: '5s' },
  folders: { share: 'share', inbox: 'inbox', scheduled: 'scheduled', results: 'results', responses: 'responses', logs: 'logs', schedule_by_name: true },
  server: { bind: '127.0.0.1', port: 8080, username: '', password: '', base_path: '/night' },
  history: { keep_days: 7 },
  assistant: { template: 'templates/settings_assistant.txt', prompt: '' },
  mcp: { enabled: false, read_token_sha256: '', write_token_sha256: '', assistant: true, hooks: [], hook_commands: false }
};

describe('SettingsPage', () => {
  beforeEach(() => {
    get(notices).forEach((notice) => dismiss(notice.id));
    vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    if (String(input).includes('/api/models')) return new Response(JSON.stringify({
      etag: '"models"', saved_in: '/srv/nightagent/config/nightagent.yaml',
      kinds: [{ name: 'openai', label: 'OpenAI-compatible endpoint', fields: [] }],
      uses: [{ name: 'report', label: 'Report generation' }, { name: 'logs', label: 'Activity inquiry' }, { name: 'settings', label: 'Settings assistant' }], items: []
    }), { headers: { 'Content-Type': 'application/json' } });
    if (String(input).includes('/api/sources')) return new Response(JSON.stringify({
      etag: '"sources"', saved_in: '/srv/nightagent/config/nightagent.yaml',
      kinds: [{ name: 'folder', label: 'Shared folder', fields: [] }],
      items: [{ id: 'default', kind: 'folder', name: 'Inbox', enabled: true, priority: 50, schedule_by_name: false, snapshot: '', read_only: false, timeout: '30s', fields: {}, builtin: true, environment: {}, status: { health: 'unknown', publishing: 0, copies_waiting: 0 } }]
    }), { headers: { 'Content-Type': 'application/json' } });
    if (String(input).endsWith('/api/settings/assist')) {
      if (init?.method === 'POST') return new Response(JSON.stringify(assistAnswer), { headers: { 'Content-Type': 'application/json' } });
      return new Response(JSON.stringify(assistInfo), { headers: { 'Content-Type': 'application/json' } });
    }
    if (String(input).endsWith('/api/projects')) return new Response(JSON.stringify({
      etag: '"projects"', saved_in: '/srv/nightagent/results/.projects/projects.json', machines: [], managed_root: '', disk: null, issue: null,
      items: [{ id: 'docs', name: 'Docs', machine: '', path: '/srv/docs', description: '', context: '', decisions: 'normal', defaults: { model: '', timeout: '', max_retries: null, extra_args: [] }, one_at_a_time: true, managed: false, origin: { kind: 'folder' }, temporary: null, state: 'active', created: '2026-12-28T02:00:00Z', edited: '2026-12-28T02:00:00Z', status: { folder: 'missing' } }]
    }), { headers: { 'Content-Type': 'application/json' } });
    if (String(input).includes('/api/folders')) return new Response(JSON.stringify(foldersView()), { headers: { 'Content-Type': 'application/json' } });
    if (String(input).includes('/api/history/storage')) return new Response(JSON.stringify({ path: '/srv/history', keep_days: 7, runs: 0, prompts: 0, bytes: 0 }), { headers: { 'Content-Type': 'application/json' } });
    if (String(input).includes('/api/status')) return new Response(JSON.stringify({ start: { ok: true } }), { headers: { 'Content-Type': 'application/json' } });
    if (String(input).endsWith('/api/runs') && init?.method === 'POST') return new Response(JSON.stringify({ id: '2026-12-25_0100' }), { status: 201, headers: { 'Content-Type': 'application/json' } });
    if (String(input).includes('/api/test/')) return new Response(JSON.stringify({ result: 'Connected', model: 'qwen', latency_ms: 42 }), { headers: { 'Content-Type': 'application/json' } });
    const body = init?.method === 'PUT' ? JSON.parse(String(init.body)) : {};
    const resultValues = Object.fromEntries(Object.entries(values).map(([group, entries]) => [group, { ...entries, ...body[group] }]));
    return new Response(JSON.stringify({ values: resultValues, environment: {}, harness_presets: [], restart_required: false }), { headers: { 'Content-Type': 'application/json' } });
    }));
  });
  afterEach(() => { vi.restoreAllMocks(); vi.unstubAllGlobals(); window.location.hash = ''; });

  it('shows loading and error states', async () => {
    let reject!: (reason: Error) => void;
    vi.mocked(fetch).mockImplementationOnce(() => new Promise((_resolve, no) => { reject = no; }));
    render(SettingsPage);
    expect(screen.getByRole('status')).toHaveTextContent('Loading settings');
    reject(new Error('offline'));
    expect(await screen.findByRole('alert')).toHaveTextContent('offline');
    await userEvent.setup().click(screen.getByRole('button', { name: 'Try again' }));
    expect(await screen.findByRole('heading', { name: 'Working hours' })).toBeVisible();
  });

  it('lists every approved section, including the Sources slot, with no Git section', async () => {
    render(SettingsPage);
    expect(await screen.findByRole('heading', { name: 'Working hours' })).toBeVisible();
    const nav = screen.getByRole('navigation', { name: 'Settings sections' });
    for (const section of ['Working hours', 'Budget & retries', 'Harness', 'LLM models', 'Activity', 'Schedules', 'Folders & history', 'Server', 'Sources', 'Projects', 'Assistant instructions', 'Connect an AI']) {
      expect(nav).toHaveTextContent(section);
    }
    expect(nav).not.toHaveTextContent('Git');
    await userEvent.setup().click(screen.getByRole('tab', { name: 'Sources' }));
    expect(await screen.findByText('Prompts come from the inbox only')).toBeVisible();
  });

  it('lets the description of a section wrap in the list on a phone', async () => {
    render(SettingsPage);
    await screen.findByRole('heading', { name: 'Working hours' });
    const tab = within(screen.getByRole('navigation', { name: 'Settings sections' })).getAllByRole('tab')[0];
    const description = tab.querySelector('.text-faint')!;
    expect(description.textContent?.length).toBeGreaterThan(10);
    expect(description).not.toHaveClass('truncate');
    expect(tab).toHaveClass('max-tab:py-2');
  });

  it('does not clip the list of sections on a phone, which reaches both edges of the screen, and clips a section', async () => {
    window.location.hash = '#settings';
    render(SettingsPage);
    await screen.findByRole('heading', { name: 'Working hours' });
    const section = document.querySelector('[data-route="settings"]')!;
    expect(screen.getByRole('tablist', { name: 'Settings' })).toHaveClass('-mx-4');
    expect(section).toHaveClass('tab:overflow-x-clip');
    expect(section).not.toHaveClass('overflow-x-clip');
    await fireEvent.click(screen.getByRole('tab', { name: 'Activity' }));
    expect(section).toHaveClass('overflow-x-clip');
  });

  it('marks the Save bar as the floor of the message boxes', async () => {
    render(SettingsPage);
    await screen.findByRole('heading', { name: 'Working hours' });
    expect(screen.getByRole('region', { name: 'Save settings' })).toHaveAttribute('data-notice-floor');
  });

  it('opens LLM models at its address', async () => {
    window.location.hash = '#settings/models';
    render(SettingsPage);
    const models = await screen.findByRole('tab', { name: 'LLM models' });
    expect(models).toHaveAttribute('id', 'tab-models');
    expect(models).toHaveAttribute('aria-selected', 'true');
    const panel = screen.getByRole('tabpanel', { name: 'LLM models' });
    expect(panel).toBeVisible();
    expect(within(panel).getByRole('heading', { name: 'Report generation' })).toBeVisible();
    expect(within(panel).getByLabelText('Part summary')).not.toBeVisible();
    await fireEvent.click(within(panel).getByText('Advanced'));
    for (const name of ['Reports at the same time', 'Retry a failed report after', 'Part summary', 'Shorter summaries', 'Final summary', 'Report page']) {
      expect(within(panel).getByLabelText(name)).toBeVisible();
    }
    expect(within(panel).queryByRole('textbox', { name: 'Server URL' })).toBeNull();
    expect(window.location.hash).toBe('#settings/models');
    expect(within(panel).getAllByText('Connections used for reports, questions about activity, the Settings assistant and the MCP assistant.')).toHaveLength(1);
  });

  it('keeps unsaved report settings while List, Canvas, Back and Forward follow the address', async () => {
    const user = userEvent.setup();
    await visit('#settings/models');
    render(SettingsPage);
    const parallel = await screen.findByRole('spinbutton', { name: 'Reports at the same time' });
    await user.clear(parallel);
    await user.type(parallel, '4');

    await user.click(screen.getByRole('link', { name: 'Show as a canvas' }));
    expect(window.location.hash).toBe('#settings/models/canvas');
    expect(parallel).toHaveValue(4);
    expect(screen.getByRole('tabpanel', { name: 'LLM models' })).not.toHaveClass('max-w-[760px]');
    await goBack();
    expect(await screen.findByRole('link', { name: 'Show as a canvas' })).toHaveAttribute('href', '#settings/models/canvas');
    expect(window.location.hash).toBe('#settings/models');
    expect(parallel).toHaveValue(4);
    window.history.forward();
    await waitFor(() => expect(window.location.hash).toBe('#settings/models/canvas'));
    expect(screen.getByRole('link', { name: 'Show as a list' })).toHaveAttribute('href', '#settings/models');
  });

  it('does not send hidden report connection values after a model changes', async () => {
    const user = userEvent.setup();
    const writes: Array<{ path: string; body: Record<string, unknown> }> = [];
    vi.mocked(fetch).mockImplementation(async (input: RequestInfo | URL, init?: RequestInit) => {
      const path = new URL(String(input)).pathname;
      const body = init?.body ? JSON.parse(String(init.body)) as Record<string, unknown> : {};
      if (init?.method === 'PUT') writes.push({ path, body });
      if (path.endsWith('/api/models') && (!init?.method || init.method === 'GET')) return new Response(JSON.stringify({
        etag: '"models-one"', saved_in: 'nightagent.yaml',
        kinds: [{ name: 'openai', label: 'OpenAI-compatible endpoint', fields: [] }],
        uses: [{ name: 'report', label: 'Report generation' }, { name: 'logs', label: 'Activity inquiry' }, { name: 'settings', label: 'Settings assistant' }],
        items: [{ id: 'lab', kind: 'openai', name: 'Lab', uses: [], fields: {}, builtin: false, environment: {} }]
      }), { headers: { 'Content-Type': 'application/json' } });
      if (path.endsWith('/api/models/lab') && init?.method === 'PUT') return new Response(JSON.stringify({
        etag: '"models-two"', moved: [],
        items: [{ id: 'lab', kind: 'openai', name: String(body.name), uses: [], fields: {}, builtin: false, environment: {} }]
      }), { headers: { 'Content-Type': 'application/json' } });
      if (path.endsWith('/api/settings') && init?.method === 'PUT') {
        const report = body.report as Record<string, unknown> | undefined;
        return new Response(JSON.stringify({
          values: { ...values, report: { ...values.report, ...report } }, environment: {}, harness_presets: [], restart_required: false
        }), { headers: { 'Content-Type': 'application/json' } });
      }
      return new Response(JSON.stringify({ values, environment: {}, harness_presets: [], restart_required: false }), { headers: { 'Content-Type': 'application/json' } });
    });
    window.location.hash = '#settings/models';
    render(SettingsPage);
    await user.click(await screen.findByRole('button', { name: 'Edit Lab' }));
    const modelName = screen.getByRole('textbox', { name: 'Name' });
    await user.clear(modelName);
    await user.type(modelName, 'Lab two');
    await user.click(within(screen.getByRole('dialog', { name: 'Edit Lab' })).getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'Edit Lab' })).toBeNull());

    const parallel = screen.getByRole('spinbutton', { name: 'Reports at the same time' });
    await user.clear(parallel);
    await user.type(parallel, '3');
    await user.click(within(screen.getByRole('region', { name: 'Unsaved changes' })).getByRole('button', { name: 'Save' }));

    await waitFor(() => expect(writes.find((write) => write.path.endsWith('/api/settings'))?.body).toEqual({ report: { parallel: 3 } }));
  });

  it('lists Projects after Sources and reads the projects when the section opens', async () => {
    const user = userEvent.setup();
    render(SettingsPage);
    await screen.findByRole('heading', { name: 'Working hours' });
    const tabs = screen.getAllByRole('tab').map((tab) => tab.getAttribute('aria-label'));
    expect(tabs.indexOf('Projects')).toBe(tabs.indexOf('Sources') + 1);
    const asked = () => vi.mocked(fetch).mock.calls.filter(([input]) => String(input).endsWith('/api/projects')).length;
    expect(asked()).toBe(0);
    await user.click(screen.getByRole('tab', { name: 'Projects' }));
    expect(window.location.hash).toBe('#settings/projects');
    const panel = screen.getByRole('tabpanel', { name: 'Projects' });
    expect(within(panel).getByRole('heading', { level: 2, name: 'Projects' })).toBeVisible();
    expect(panel).toHaveTextContent('A project is a name for a folder that prompts can work in. Any folder will do; git is not needed. Projects are optional: prompts without one run as always.');
    expect(within(panel).getByRole('link', { name: 'prompts without one' })).toHaveAttribute('href', '#settings/harness');
    // The row of the list on a phone has a short text that is not cut more than the others.
    expect(screen.getByRole('tab', { name: 'Projects' })).toHaveTextContent('Names for folders that prompts can work in.');
    // The section has no control of its own, so the panel itself takes keyboard focus.
    expect(panel).toHaveAttribute('tabindex', '0');
    const row = within(await within(panel).findByRole('table', { name: 'Projects' })).getByRole('row', { name: /Docs/ });
    expect(within(row).getByText('Folder missing')).toBeVisible();
    expect(asked()).toBe(1);
    // The section has no settings of its own: nothing is unsaved and nothing can be saved.
    expect(screen.getByRole('region', { name: 'Save settings' })).toHaveTextContent('No changes');
    expect(within(panel).queryByRole('textbox')).not.toBeInTheDocument();
  });

  it('gives no other panel a place in the keyboard order', async () => {
    render(SettingsPage);
    await screen.findByRole('heading', { name: 'Working hours' });
    expect(screen.getByRole('tabpanel', { name: 'Working hours' })).not.toHaveAttribute('tabindex');
  });

  it('opens the earlier address of Projects without asking about unsaved settings', async () => {
    const user = userEvent.setup();
    window.location.hash = '#settings';
    render(SettingsPage);
    setTime(await screen.findByLabelText('Start'), '22:45');
    const link = document.createElement('a');
    link.href = '#projects';
    document.body.append(link);
    await user.click(link);
    link.remove();
    await waitFor(() => expect(window.location.hash).toBe('#projects'));
    expect(screen.queryByRole('alertdialog')).toBeNull();
    // The changes stay, and so does the page: the router leads the address to Settings › Projects.
    await user.click(screen.getByRole('tab', { name: 'Working hours' }));
    expect(screen.getByLabelText('Start')).toHaveValue('22:45');
    expect(screen.getByRole('region', { name: 'Unsaved changes' })).toBeVisible();
  });

  it('opens on Projects at its address, with the harness folder in the words of an empty list', async () => {
    const answer = vi.mocked(fetch).getMockImplementation()!;
    vi.mocked(fetch).mockImplementation(async (input, init) => String(input).endsWith('/api/projects')
      ? new Response(JSON.stringify({ etag: '"projects"', saved_in: '', items: [] }), { headers: { 'Content-Type': 'application/json' } })
      : answer(input, init));
    window.location.hash = '#settings/projects';
    render(SettingsPage);
    expect(await screen.findByRole('tab', { name: 'Projects' })).toHaveAttribute('aria-selected', 'true');
    expect(await screen.findByRole('heading', { name: 'No projects yet' })).toBeVisible();
    expect(screen.getByRole('tabpanel', { name: 'Projects' })).toHaveTextContent('Prompts work in the harness folder, /home/night/work, or in the folder they name.');
  });

  it('opens on Sources at its address, and leaves that address with the section', async () => {
    const user = userEvent.setup();
    window.location.hash = '#settings/sources';
    render(SettingsPage);
    expect(await screen.findByRole('tab', { name: 'Sources' })).toHaveAttribute('aria-selected', 'true');
    const length = window.history.length;
    await user.click(screen.getByRole('tab', { name: 'Folders & history' }));
    expect(screen.getByRole('tab', { name: 'Folders & history' })).toHaveAttribute('aria-selected', 'true');
    expect(window.location.hash).toBe('#settings/folders');
    expect(window.history.length).toBe(length);
  });

  it.each([
    ['sources', 'Sources', 'Prompts come from the inbox only'],
    ['models', 'LLM models', 'No LLM models']
  ] as const)('goes down to directly addressed %s on a phone once its content has its height', async (section, heading, content) => {
    const scrolled = vi.fn(() => expect(screen.getByText(content)).toBeVisible());
    vi.stubGlobal('matchMedia', () => ({ matches: true }));
    Element.prototype.scrollIntoView = scrolled;
    try {
      window.location.hash = `#settings/${section}`;
      render(SettingsPage);
      await waitFor(() => expect(scrolled).toHaveBeenCalledOnce());
      expect(scrolled.mock.contexts[0]).toHaveTextContent(heading);
    } finally { Reflect.deleteProperty(Element.prototype, 'scrollIntoView'); }
  });

  it('follows the address between Settings and Sources without asking about unsaved settings', async () => {
    const user = userEvent.setup();
    window.location.hash = '#settings';
    render(SettingsPage);
    setTime(await screen.findByLabelText('Start'), '22:45');
    for (const [hash, tab] of [['#settings/sources', 'Sources'], ['#settings', 'Working hours']]) {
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
    await user.click(await screen.findByRole('tab', { name: 'Working hours' }));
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
    await visit('#activity', '#runs', '#settings');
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
    expect(window.location.hash).toBe('#activity');
  });

  it('opens Connect an AI by its address, with every setting of the section on the page', async () => {
    const connect = {
      enabled: false, path: '/night/mcp', login: true, tokens: { read: false, write: false }, environment: {}, instructions: 'NightAgent runs prompts.',
      tools: [], events: ['run_finished'], hooks: [], hook_commands: false, assistant_problem: 'No model has the use MCP assistant.'
    };
    const answer = vi.mocked(fetch).getMockImplementation()!;
    vi.mocked(fetch).mockImplementation(async (input, init) => String(input).endsWith('/api/connect') ? new Response(JSON.stringify(connect)) : answer(input, init));
    const user = userEvent.setup();
    window.location.hash = '#settings/mcp';
    render(SettingsPage);
    expect(await screen.findByText('No model has the use MCP assistant.')).toBeVisible();
    const shown = [...document.querySelectorAll<HTMLElement>('[data-key]')];
    expect(shown.map((item) => item.dataset.key).sort()).toEqual(Object.keys(values.mcp).map((key) => `mcp.${key}`).sort());
    for (const item of shown) expect(document.getElementById(item.getAttribute('aria-labelledby') ?? '')?.textContent, item.dataset.key).toBeTruthy();
    await user.click(screen.getByRole('switch', { name: 'Let AI sessions connect' }));
    await user.click(screen.getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(vi.mocked(fetch).mock.calls.find(([, init]) => init?.method === 'PUT')?.[1]?.body).toBe(JSON.stringify({ mcp: { enabled: true } })));
  });

  it('has a place for every setting of the service', () => {
    // The API sends the groups and keys of defaults() in config.go.
    const defaults = /func defaults\(\) config \{([\s\S]*?)\n\}/.exec(goConfig)?.[1] ?? '';
    const groups = [...defaults.matchAll(/^\t\t"([a-z]+)":\s*\{(.*)\},$/gm)];
    const settings = Object.fromEntries(groups.map(([, group, keys]) => [group, Object.fromEntries([...keys.matchAll(/"([a-z_]+)":/g)].map(([, key]) => [key, '']))]));
    const known = Object.entries(settings).flatMap(([group, keys]) => Object.keys(keys).map((key) => `${group}.${key}`));
    expect(known).toEqual(expect.arrayContaining(['schedule.days', 'files.max_mb', 'files.max_count', 'server.password']));
    const modelFields = ['report.url', 'report.model', 'report.token', 'report.context_window', 'report.reasoning_effort', 'report.reserved_output', 'report.temperature', 'report.request_timeout', 'report.chars_per_token'];
    expect(sections.flatMap((section) => keysFor(settings, section.id)).sort()).toEqual(known.filter((key) => !modelFields.includes(key)).sort());
    expect(sections.flatMap((section) => keysFor(settings, section.id))).toEqual(expect.not.arrayContaining(modelFields));
    expect(labelFor('files.max_mb')).toBe('Files of one prompt up to');
    expect(helpFor('files.max_mb')).toMatch(/MiB.*1 to 1024/);
    expect(helpFor('files.max_count')).toMatch(/1 to 10000/);
    expect(describeFor('harness.resume_command')).toBe(`${labelFor('harness.resume_command')}. ${helpFor('harness.resume_command')}`);
    for (const key of known) {
      const text = helpFor(key);
      expect(text, key).toBeTruthy();
      if (!text) continue;
      expect(text, key).not.toMatch(/^Configure\b/i);
      const words = labelFor(key).toLowerCase().match(/[a-z0-9]+/g)?.join('\\s+') ?? '';
      expect(text.toLowerCase(), key).not.toMatch(new RegExp(`\\b${words}\\b`));
    }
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

    expect(fetch).toHaveBeenCalledWith(expect.stringContaining('/api/settings'), expect.objectContaining({
      method: 'PUT', body: JSON.stringify({ budget: { max_retries: 1 } })
    }));
  });

  it('shows an action failure as a notice while the settings stay on screen', async () => {
    const user = userEvent.setup();
    vi.mocked(fetch).mockImplementation(async (input: RequestInfo | URL, init?: RequestInit) => {
      if (init?.method === 'PUT') return new Response(JSON.stringify({ error: 'The settings file is not writable.' }), { status: 500, headers: { 'Content-Type': 'application/json' } });
      if (String(input).includes('/api/models')) return new Response(JSON.stringify({ etag: '"models"', saved_in: 'nightagent.yaml', kinds: [], uses: [], items: [] }), { headers: { 'Content-Type': 'application/json' } });
      return new Response(JSON.stringify({ values, environment: {}, harness_presets: [], restart_required: false }), { headers: { 'Content-Type': 'application/json' } });
    });
    render(SettingsPage);
    await setTime(await screen.findByLabelText('Start'), '20:00');
    await user.click(within(screen.getByRole('region', { name: 'Unsaved changes' })).getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(get(notices)[0]).toMatchObject({ tone: 'error', text: 'The settings were not saved. Try again.', detail: 'The settings file is not writable.' }));
    expect(screen.getByRole('heading', { name: 'Working hours' })).toBeVisible();
  });

  it('keeps a refused settings save as a notice after leaving the page', async () => {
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
    const view = render(SettingsPage);
    await setTime(await screen.findByLabelText('Start'), '20:00');
    await user.click(within(screen.getByRole('region', { name: 'Unsaved changes' })).getByRole('button', { name: 'Save' }));
    await putStarted;

    view.unmount();
    releasePut(new Response(JSON.stringify({ error: 'The settings file is not writable.' }), { status: 500, headers: { 'Content-Type': 'application/json' } }));

    await waitFor(() => expect(get(notices).find(({ key }) => key === 'action:settings-save')).toMatchObject({
      tone: 'error', text: 'The settings were not saved. Try again.', detail: 'The settings file is not writable.'
    }));
  });

  it('keeps a refused connection test as a notice after leaving the page', async () => {
    const user = userEvent.setup();
    let rejectTest!: (reason: Error) => void;
    let signalTestStarted!: () => void;
    const testStarted = new Promise<void>((resolve) => { signalTestStarted = resolve; });
    const testResponse = new Promise<Response>((_resolve, reject) => { rejectTest = reject; });
    const normal = vi.mocked(fetch).getMockImplementation()!;
    vi.mocked(fetch).mockImplementation((input: RequestInfo | URL, init?: RequestInit) => {
      if (String(input).includes('/api/test/harness') && init?.method === 'POST') {
        signalTestStarted();
        return testResponse;
      }
      return normal(input, init);
    });
    const view = render(SettingsPage);
    await user.click(await screen.findByRole('tab', { name: 'Harness' }));
    await user.click(screen.getByRole('button', { name: 'Test harness' }));
    await testStarted;

    view.unmount();
    rejectTest(new Error('offline'));

    await waitFor(() => expect(get(notices).find(({ key }) => key === 'action:test-harness')).toMatchObject({
      tone: 'error', text: 'The connection test could not run. Try again.'
    }));
  });

  it.each(['schedule.days', 'schedule.start', 'assistant.prompt'])('shows and clears a save error at %s', async (key) => {
    const user = userEvent.setup();
    render(SettingsPage);
    await setTime(await screen.findByLabelText('Start'), '20:00');
    const error = key + ' is invalid.';
    vi.mocked(fetch).mockResolvedValueOnce(new Response(JSON.stringify({ error, code: 'invalid_settings' }), {
      status: 400, headers: { 'Content-Type': 'application/json' }
    }));
    await user.click(within(screen.getByRole('region', { name: 'Unsaved changes' })).getByRole('button', { name: 'Save' }));
    const problem = await screen.findByRole('alert');
    const field = document.querySelector<HTMLElement>(`[data-key="${key}"]`)!;
    expect(problem).toHaveTextContent(error);
    expect(field.closest('.min-w-0')).toContainElement(problem);
    expect(field).toHaveFocus();
    expect(field).toHaveAttribute('aria-invalid', 'true');
    if (key === 'schedule.days') expect(field).toHaveAccessibleDescription(error);
    if (key === 'schedule.days') await user.click(screen.getByRole('button', { name: 'Friday' }));
    else await fireEvent.input(field, { target: { value: key === 'schedule.start' ? '21:00' : 'New instructions' } });
    expect(field).not.toHaveAttribute('aria-invalid');
    expect(problem).not.toBeInTheDocument();
  });

  describe('the part for prompts without a project', () => {
    const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } });
    const withFolder = () => {
      const settings = { ...values, harness: { ...values.harness, output_dir: '/srv/out', output_per_step: true, output_note: '' } };
      const note = { text: 'In {output_dir}.', default_text: 'In {output_dir}.', is_default: true, path: '/srv/output.txt', editable: true, problem: '', output_dir: '/srv/out' };
      vi.mocked(fetch).mockImplementation(async (input: RequestInfo | URL, init?: RequestInit) => {
        const path = new URL(String(input)).pathname.replace('/api/', '');
        if (path === 'output-note') return Response.json(note, { headers: { ETag: '"1"' } });
        if (path === 'settings' && init?.method === 'PUT') return json({ error: 'harness.output_dir must be a full path.', code: 'invalid_settings' }, 400);
        if (path === 'settings') return json({ values: settings, environment: {}, harness_presets: [], restart_required: false, etag: '"s"' });
        return json({ start: { ok: true } });
      });
    };

    it('draws the folder once, between the plain fields and Advanced, with the note under it', async () => {
      withFolder();
      render(SettingsPage);
      await userEvent.setup().click(await screen.findByRole('tab', { name: 'Harness' }));
      const heading = await screen.findByRole('heading', { level: 3, name: 'Prompts without a project' });
      expect(document.querySelectorAll('[data-key="harness.output_dir"]')).toHaveLength(1);
      const follows = (first: Element, second: Element) => !!(first.compareDocumentPosition(second) & Node.DOCUMENT_POSITION_FOLLOWING);
      const folder = screen.getByLabelText('Output folder');
      expect(follows(document.querySelector('[data-key="harness.command"]')!, heading)).toBe(true);
      expect(follows(heading, folder)).toBe(true);
      expect(follows(folder, await screen.findByRole('button', { name: 'Edit the note' }))).toBe(true);
      expect(follows(screen.getByRole('button', { name: 'Edit the note' }), document.querySelector('[data-advanced]')!)).toBe(true);
      expect(document.querySelector('[data-advanced] [data-key="harness.output_dir"]')).toBeNull();
    });

    it('draws the switch for a folder of its own in the same part, and not under Advanced', async () => {
      withFolder();
      render(SettingsPage);
      await userEvent.setup().click(await screen.findByRole('tab', { name: 'Harness' }));
      const heading = await screen.findByRole('heading', { level: 3, name: 'Prompts without a project' });
      const box = await screen.findByRole('checkbox', { name: 'A folder for each prompt' });
      expect(document.querySelectorAll('[data-key="harness.output_per_step"]')).toHaveLength(1);
      expect(document.querySelector('[data-advanced] [data-key="harness.output_per_step"]')).toBeNull();
      const follows = (first: Element, second: Element) => !!(first.compareDocumentPosition(second) & Node.DOCUMENT_POSITION_FOLLOWING);
      expect(follows(heading, box)).toBe(true);
      expect(follows(screen.getByLabelText('Output folder'), box)).toBe(true);
      expect(follows(box, await screen.findByRole('button', { name: 'Edit the note' }))).toBe(true);
    });

    it('shows the example folder in the note when the switch is on, also before saving', async () => {
      withFolder();
      render(SettingsPage);
      await userEvent.setup().click(await screen.findByRole('tab', { name: 'Harness' }));
      const box = await screen.findByRole('checkbox', { name: 'A folder for each prompt' });
      expect(box).toBeChecked();
      expect((await screen.findByTestId('note-preview')).textContent).toBe('In /srv/out/k7m2x4q5w3hn6tbd.');
      await userEvent.setup().click(box);
      await waitFor(() => expect(screen.getByTestId('note-preview').textContent).toBe('In /srv/out.'));
    });

    it('shows a refused folder in its part and gives it the focus', async () => {
      withFolder();
      const user = userEvent.setup();
      render(SettingsPage);
      await user.click(await screen.findByRole('tab', { name: 'Harness' }));
      await fireEvent.input(await screen.findByLabelText('Output folder'), { target: { value: 'relative' } });
      await user.click(within(screen.getByRole('region', { name: 'Unsaved changes' })).getByRole('button', { name: 'Save' }));
      const field = document.querySelector<HTMLElement>('[data-key="harness.output_dir"]')!;
      const problem = await screen.findByRole('alert');
      expect(problem).toHaveTextContent('harness.output_dir must be a full path.');
      expect(field.closest('div.min-w-0')).toContainElement(problem);
      expect(field).toHaveFocus();
      expect(screen.getByRole('heading', { level: 3, name: 'Prompts without a project' })).toBeVisible();
    });
  });

  it('opens Working hours when an error names folders.schedule_by_name', async () => {
    const user = userEvent.setup();
    vi.mocked(fetch).mockImplementation(async (input: RequestInfo | URL, init?: RequestInit) => {
      if (String(input).includes('/api/status')) return new Response(JSON.stringify({ start: { ok: true } }), { headers: { 'Content-Type': 'application/json' } });
      if (init?.method === 'PUT') return new Response(JSON.stringify({ error: 'folders.schedule_by_name cannot be changed.', code: 'invalid_settings' }), { status: 400, headers: { 'Content-Type': 'application/json' } });
      return new Response(JSON.stringify({ values, environment: {}, harness_presets: [], restart_required: false }), { headers: { 'Content-Type': 'application/json' } });
    });
    render(SettingsPage);
    await user.click(await screen.findByRole('tab', { name: 'Server' }));
    await user.type(document.querySelector<HTMLInputElement>('[data-key="server.base_path"]')!, '-new');
    await user.click(within(screen.getByRole('region', { name: 'Unsaved changes' })).getByRole('button', { name: 'Save' }));

    await waitFor(() => expect(screen.getByRole('tab', { name: 'Working hours' })).toHaveAttribute('aria-selected', 'true'));
    expect(screen.getByRole('switch', { name: 'Run new inbox files by their names' })).toHaveFocus();
  });

  it('shows an info button for a field, none in the hours form, and closes one on Escape', async () => {
    const user = userEvent.setup();
    render(SettingsPage);
    await screen.findByRole('heading', { name: 'Working hours' });
    // The form of the working hours has no titles, so it has no info buttons either.
    for (const name of ['Start', 'End', 'Time zone']) expect(screen.queryByRole('button', { name: `About ${name}` })).toBeNull();
    await user.click(screen.getByRole('tab', { name: 'Harness' }));
    await user.click(screen.getByRole('button', { name: 'About Command' }));
    expect(screen.getByRole('dialog', { name: 'Command' })).toBeVisible();
    await fireEvent.keyDown(window, { key: 'Escape' });
    expect(screen.queryByRole('dialog', { name: 'Command' })).not.toBeInTheDocument();
  });

  it('keeps compact Server labels below desk width and levels them in two columns', async () => {
    const user = userEvent.setup();
    render(SettingsPage);
    await user.click(await screen.findByRole('tab', { name: 'Server' }));

    const userNameRow = document.querySelector('label[for="setting-server-username"]')?.parentElement;
    const passwordRow = document.querySelector('label[for="setting-server-password"]')?.parentElement;
    expect(userNameRow).toHaveClass('min-h-6', 'desk:h-8');
    expect(passwordRow).toHaveClass('min-h-6', 'desk:h-8');
    expect(userNameRow).not.toHaveClass('h-11', 'tab:h-8');
    const help = within(passwordRow as HTMLElement).getByRole('button', { name: 'About Password' });
    expect(help.closest('[data-setting-help]')).toHaveClass('[&_button]:size-11', 'tab:[&_button]:size-8');
  });

  it('keeps scheduling by name in Working hours, without a Run now button', async () => {
    const user = userEvent.setup();
    render(SettingsPage);
    expect(await screen.findByRole('heading', { name: 'Working hours' })).toBeVisible();
    const toggle = screen.getByRole('switch', { name: 'Run new inbox files by their names' });
    expect(screen.queryByRole('button', { name: 'Run now' })).toBeNull();
    for (const name of ['Prompts at once', 'Branch name']) expect(screen.queryByLabelText(name)).toBeNull();
    expect(toggle).toHaveAttribute('aria-checked', 'true');
    await user.click(screen.getByRole('button', { name: 'About Run new inbox files by their names' }));
    expect(screen.getByRole('dialog', { name: 'Run new inbox files by their names' })).toHaveTextContent("On: every start runs the inbox's files, ordered by their names, as before. Off: files only wait until you add them to the queue on the Prompts page or through the API.");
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
    expect(fetch).toHaveBeenCalledWith(expect.stringContaining('/api/settings'), expect.objectContaining({
      method: 'PUT', body: JSON.stringify({ folders: { schedule_by_name: true } })
    }));
    await user.click(screen.getByRole('tab', { name: 'Folders & history' }));
    expect(screen.queryByRole('switch', { name: 'Run new inbox files by their names' })).toBeNull();
  });

  it('reads whether a run can start only while Working hours is shown and stops after leaving', async () => {
    const normal = vi.mocked(fetch).getMockImplementation()!;
    let statusReads = 0;
    vi.mocked(fetch).mockImplementation((input, init) => {
      if (!String(input).includes('/api/status')) return normal(input, init);
      statusReads += 1;
      return Promise.resolve(new Response(JSON.stringify({
        start: statusReads === 1 ? { ok: false, code: 'run_active' } : { ok: true }
      }), { headers: { 'Content-Type': 'application/json' } }));
    });
    // waitFor takes intervals too: the page's own is the first.
    const pollers: Array<() => void> = [];
    const interval = vi.spyOn(window, 'setInterval').mockImplementation((handler) => {
      pollers.push(handler as () => void);
      return pollers.length as never;
    });
    const clear = vi.spyOn(window, 'clearInterval');
    const page = render(SettingsPage);
    await screen.findByRole('heading', { name: 'Working hours' });
    await waitFor(() => expect(statusReads).toBe(1));

    pollers[0]();
    await waitFor(() => expect(statusReads).toBe(2));
    await fireEvent.click(screen.getByRole('tab', { name: 'Harness' }));
    pollers[0]();
    await Promise.resolve();
    expect(statusReads).toBe(2);

    await fireEvent.click(screen.getByRole('tab', { name: 'Working hours' }));
    await waitFor(() => expect(statusReads).toBe(3));
    page.unmount();
    pollers[0]();
    await Promise.resolve();
    expect(statusReads).toBe(3);
    expect(interval.mock.calls.filter(([, delay]) => Number(delay) >= 1_000)).toHaveLength(1);
    expect(clear).toHaveBeenCalledWith(1);
  });

  describe('Working hours controls', () => {
    const save = (user: ReturnType<typeof userEvent.setup>) => user.click(within(screen.getByRole('region', { name: 'Unsaved changes' })).getByRole('button', { name: 'Save' }));

    it('shows the days as buttons instead of a JSON text box, with the saved day pressed', async () => {
      render(SettingsPage);
      const group = await screen.findByRole('group', { name: 'Days' });
      expect(screen.queryByRole('textbox', { name: 'Days' })).toBeNull();
      expect(within(group).getByRole('button', { name: 'Monday' })).toHaveAttribute('aria-pressed', 'true');
      expect(within(group).getByRole('button', { name: 'Sunday' })).toHaveAttribute('aria-pressed', 'false');
      expect(screen.getByRole('group', { name: 'Mon 22:30–06:00' })).toContainElement(group);
    });

    it('saves the picked days as full English names in calendar order and marks the page changed', async () => {
      const user = userEvent.setup();
      render(SettingsPage);
      await user.click(await screen.findByRole('button', { name: 'Saturday' }));
      await user.click(screen.getByRole('button', { name: 'Sunday' }));
      expect(screen.getByRole('region', { name: 'Unsaved changes' })).toHaveTextContent('1 change');
      await save(user);
      expect(fetch).toHaveBeenCalledWith(expect.stringContaining('/api/settings'), expect.objectContaining({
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
      expect(screen.getByText('No day picked: nothing starts by itself.')).toBeVisible();
      await save(user);
      expect(fetch).toHaveBeenCalledWith(expect.stringContaining('/api/settings'), expect.objectContaining({
        method: 'PUT', body: JSON.stringify({ schedule: { days: [] } })
      }));
    });

    it('says how long the hours are, and follows both times', async () => {
      render(SettingsPage);
      const length = () => document.querySelector('[data-length]');
      const end = await screen.findByLabelText('End');
      expect(end).toHaveValue('06:00');
      expect(length()).toHaveTextContent(/^7 h 30 m, to the next day$/);
      setTime(end, '23:30');
      await waitFor(() => expect(length()).toHaveTextContent(/^1 h$/));
      setTime(screen.getByLabelText('Start'), '23:45');
      await waitFor(() => expect(length()).toHaveTextContent(/^23 h 45 m, to the next day$/));
      setTime(screen.getByLabelText('Start'), '23:30');
      await waitFor(() => expect(length()).toHaveTextContent(/^24 h$/));
      expect(document.querySelector('[data-next-day]')).toBeNull();
    });

    it('uses text fields on the 24-hour clock for Start and End, not the time input of the browser', async () => {
      render(SettingsPage);
      for (const label of ['Start', 'End']) {
        const field = await screen.findByLabelText(label);
        expect(field).toHaveAttribute('type', 'text');
        expect(field).toHaveAttribute('inputmode', 'numeric');
      }
      expect(screen.getByLabelText('Start')).toHaveValue('22:30');
    });

    it('reads an empty End as 24 hours and saves it as the start again', async () => {
      const user = userEvent.setup();
      render(SettingsPage);
      const end = await screen.findByLabelText('End');
      setTime(end, '');
      await fireEvent.blur(end);
      expect(end).toHaveValue('22:30');
      expect(document.querySelector('[data-length]')).toHaveTextContent(/^24 h$/);
      expect(screen.queryByRole('button', { name: /^Clear/ })).toBeNull();
      await save(user);
      expect(fetch).toHaveBeenCalledWith(expect.stringContaining('/api/settings'), expect.objectContaining({
        method: 'PUT', body: JSON.stringify({ schedule: { stop_after: '22:30' } })
      }));
    });

    it('uses the same time field for the cutoff, and may leave it empty', async () => {
      const user = userEvent.setup();
      render(SettingsPage);
      await user.click(await screen.findByRole('tab', { name: 'Budget & retries' }));
      const cutoff = screen.getByLabelText('Cutoff');
      expect(cutoff).toHaveAttribute('type', 'text');
      expect(cutoff).toHaveValue('');
      expect(document.querySelector('[data-note]')).toBeNull();
      setTime(cutoff, '25:00');
      await fireEvent.blur(cutoff);
      expect(document.querySelector('[data-note]')).toHaveTextContent('“25:00” is not a time. Write it like 18:30.');
      setTime(cutoff, '5');
      await fireEvent.blur(cutoff);
      expect(cutoff).toHaveValue('05:00');
      expect(document.querySelector('[data-note]')).toBeNull();
      await save(user);
      expect(fetch).toHaveBeenCalledWith(expect.stringContaining('/api/settings'), expect.objectContaining({
        method: 'PUT', body: JSON.stringify({ budget: { cutoff: '05:00' } })
      }));
    });

    it('saves End as the plain HH:MM text', async () => {
      const user = userEvent.setup();
      render(SettingsPage);
      setTime(await screen.findByLabelText('End'), '0730');
      await save(user);
      expect(fetch).toHaveBeenCalledWith(expect.stringContaining('/api/settings'), expect.objectContaining({
        method: 'PUT', body: JSON.stringify({ schedule: { stop_after: '07:30' } })
      }));
    });
  });

  describe('Settings assistant', () => {
    const ask = async (user: ReturnType<typeof userEvent.setup>, text = 'Run every weekday from 10pm to 6am') => {
      await user.click(await screen.findByText('Ask the assistant', { selector: 'summary' }));
      await user.type(screen.getByLabelText('What should the settings do?'), text);
      await user.click(screen.getByRole('button', { name: 'Generate' }));
    };
    beforeEach(() => {
      assistAnswer = {
        changes: [
          { key: 'schedule.days', value: ['Monday', 'Tuesday', 'Wednesday', 'Thursday', 'Friday'], reason: 'Every weekday.' },
          { key: 'schedule.start', value: '22:00', reason: 'From ten at night.' },
          { key: 'budget.max_retries', value: 5, reason: 'Retry more.' }
        ],
        rejected: [{ key: 'server.port', kind: 'refused', reason: 'Change it by hand.' }], note: ''
      };
    });
    const puts = () => vi.mocked(fetch).mock.calls.filter(([, init]) => init?.method === 'PUT');

    it('opens LLM models for an applied report proposal', async () => {
      assistAnswer = { changes: [{ key: 'report.parallel', value: 4, reason: 'More reports.' }], rejected: [], note: '' };
      const user = userEvent.setup();
      render(SettingsPage);
      await ask(user, 'Write four reports at once');
      await user.click(await screen.findByRole('button', { name: 'Apply to form (1)' }));
      expect(screen.getByText(/in the form: LLM models/)).toBeVisible();
      expect(screen.getByRole('tab', { name: 'LLM models' })).toHaveAttribute('aria-selected', 'true');
      expect(screen.getByLabelText('Reports at the same time')).toHaveValue(4);
    });

    it('sits above every section and reads the assistant state when it is opened', async () => {
      const user = userEvent.setup();
      render(SettingsPage);
      await screen.findByRole('heading', { name: 'Working hours' });
      expect(vi.mocked(fetch).mock.calls.some(([url]) => String(url).endsWith('/api/settings/assist'))).toBe(false);
      await user.click(screen.getByText('Ask the assistant', { selector: 'summary' }));
      expect(await screen.findByText(/It asks qwen3 at models.internal/)).toBeVisible();
      await user.click(screen.getByRole('tab', { name: 'Harness' }));
      expect(screen.getByLabelText('What should the settings do?')).toBeVisible();
    });

    it('fills the chosen values into the form as unsaved edits, and saves nothing', async () => {
      const user = userEvent.setup();
      render(SettingsPage);
      await ask(user);
      await user.click(await screen.findByRole('checkbox', { name: 'Apply Max retries' }));
      await user.click(screen.getByRole('button', { name: 'Apply to form (2)' }));
      expect(await screen.findByText(/2 changes are in the form: Working hours \(2\)/)).toBeVisible();
      const bar = screen.getByRole('region', { name: 'Unsaved changes' });
      expect(bar).toHaveTextContent('2 changes');
      expect(screen.getByLabelText('Start')).toHaveValue('22:00');
      expect(screen.getByRole('button', { name: 'Friday' })).toHaveAttribute('aria-pressed', 'true');
      expect(screen.getByRole('button', { name: 'Sunday' })).toHaveAttribute('aria-pressed', 'false');
      expect(screen.getByRole('tab', { name: 'Working hours' })).toHaveTextContent('Working hours');
      expect(puts()).toHaveLength(0);
      await user.click(screen.getByRole('tab', { name: 'Budget & retries' }));
      expect(screen.getByRole('spinbutton', { name: 'Max retries' })).toHaveValue(3);
    });

    it('puts the values into the body of the normal Save, in their stored form', async () => {
      const user = userEvent.setup();
      render(SettingsPage);
      await ask(user);
      await user.click(await screen.findByRole('button', { name: /Apply to form/ }));
      await user.click(within(screen.getByRole('region', { name: 'Unsaved changes' })).getByRole('button', { name: 'Save' }));
      expect(puts()).toHaveLength(1);
      expect(JSON.parse(String(puts()[0][1]?.body))).toEqual({
        schedule: { days: ['Monday', 'Tuesday', 'Wednesday', 'Thursday', 'Friday'], start: '22:00' }, budget: { max_retries: 5 }
      });
    });

    it('discards what was applied like any other edit', async () => {
      const user = userEvent.setup();
      render(SettingsPage);
      await ask(user);
      await user.click(await screen.findByRole('button', { name: /Apply to form/ }));
      await user.click(within(screen.getByRole('region', { name: 'Unsaved changes' })).getByRole('button', { name: 'Discard' }));
      expect(screen.getByLabelText('Start')).toHaveValue('22:30');
      expect(screen.queryByRole('region', { name: 'Unsaved changes' })).toBeNull();
    });

    it('does not fill in a setting that the environment holds', async () => {
      vi.mocked(fetch).mockImplementation(async (input: RequestInfo | URL, init?: RequestInit) => {
        const url = String(input);
        const json = (body: unknown) => new Response(JSON.stringify(body), { headers: { 'Content-Type': 'application/json' } });
        if (url.endsWith('/api/settings/assist')) return json(init?.method === 'POST' ? assistAnswer : assistInfo);
        return json({ values, environment: { 'schedule.start': 'NIGHTAGENT_SCHEDULE_START' }, harness_presets: [], restart_required: false });
      });
      const user = userEvent.setup();
      render(SettingsPage);
      await ask(user);
      const start = await screen.findByRole('checkbox', { name: 'Apply Start' });
      expect(start).toBeDisabled();
      await user.click(screen.getByRole('button', { name: /Apply to form/ }));
      expect(screen.getByLabelText('Start')).toHaveValue('22:30');
      expect(screen.getByRole('region', { name: 'Unsaved changes' })).toHaveTextContent('2 changes');
    });

    it('shows the error of the service and leaves the form alone', async () => {
      vi.mocked(fetch).mockImplementation(async (input: RequestInfo | URL, init?: RequestInit) => {
        const url = String(input);
        const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } });
        if (url.endsWith('/api/settings/assist')) return init?.method === 'POST' ? json({ error: 'The model server failed: 500', code: 'model_error' }, 502) : json(assistInfo);
        return json({ values, environment: {}, harness_presets: [], restart_required: false });
      });
      const user = userEvent.setup();
      render(SettingsPage);
      await ask(user);
      expect(await screen.findByRole('alert')).toHaveTextContent('The model server failed: 500');
      expect(screen.queryByRole('region', { name: 'Unsaved changes' })).toBeNull();
    });

    it('has a tab for its instructions with the shipped text, Reset to default, and a dirty state', async () => {
      const user = userEvent.setup();
      render(SettingsPage);
      await user.click(await screen.findByRole('tab', { name: 'Assistant instructions' }));
      const box = await screen.findByLabelText('Instructions');
      await waitFor(() => expect(box).toHaveValue('Shipped instructions.'));
      expect(screen.getByLabelText('Shipped instructions file')).toHaveValue('templates/settings_assistant.txt');
      expect(await screen.findByText(/The assistant asks qwen3 at models.internal/)).toBeVisible();
      await user.type(box, ' Mine.');
      expect(screen.getByRole('region', { name: 'Unsaved changes' })).toHaveTextContent('1 change');
      await user.click(within(screen.getByRole('region', { name: 'Unsaved changes' })).getByRole('button', { name: 'Save' }));
      expect(JSON.parse(String(puts()[0][1]?.body))).toEqual({ assistant: { prompt: 'Shipped instructions. Mine.' } });
    });

    it('resets its instructions to the shipped ones', async () => {
      vi.mocked(fetch).mockImplementation(async (input: RequestInfo | URL, init?: RequestInit) => {
        const url = String(input);
        const json = (body: unknown) => new Response(JSON.stringify(body), { headers: { 'Content-Type': 'application/json' } });
        if (url.endsWith('/api/settings/assist')) return json(assistInfo);
        return json({ values: { ...values, assistant: { ...values.assistant, prompt: 'Own text.' } }, environment: {}, harness_presets: [], restart_required: false });
      });
      const user = userEvent.setup();
      render(SettingsPage);
      await user.click(await screen.findByRole('tab', { name: 'Assistant instructions' }));
      expect(await screen.findByLabelText('Instructions')).toHaveValue('Own text.');
      await user.click(screen.getByRole('button', { name: 'Reset to default' }));
      await waitFor(() => expect(screen.getByLabelText('Instructions')).toHaveValue('Shipped instructions.'));
      expect(screen.getByRole('region', { name: 'Unsaved changes' })).toHaveTextContent('1 change');
    });
  });
});
