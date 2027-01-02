import { get } from 'svelte/store';
import { render, screen, waitFor, within } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { displayZone } from '../../lib/format';
import { dismiss, notices } from '../../lib/notices';
import ConnectSettings from './ConnectSettings.svelte';
import { argumentLines, hookProblem, readableOnTheWay, recipes, tryToken, type ConnectInfo } from './connect';

const base: ConnectInfo = {
  enabled: true, path: '/night/mcp', login: true, instructions: 'NightAgent runs prompts.\nChanges take two calls.', hook_commands: false,
  events: ['step_finished', 'step_failed', 'run_finished'], tokens: { read: false, write: true }, environment: {},
  tools: [
    { name: 'night_look', title: 'Look at NightAgent', about: 'Read one thing.', writes: false, hidden: false },
    { name: 'night_plan', title: 'Plan a change', about: 'Prepare one change.', writes: true, hidden: false }
  ],
  hooks: [], assistant_model: 'qwen/qwen3'
};
const values = { enabled: true, assistant: true, hooks: [] as unknown[], hook_commands: false };
const json = (body: unknown, status = 200) => new Response(typeof body === 'string' ? body : JSON.stringify(body), { status });

let info: ConnectInfo;
let calls: Array<{ path: string; method: string; body: unknown; headers: Headers; credentials?: string }>;
let mcp: () => Response;

beforeEach(() => {
  get(notices).forEach((notice) => dismiss(notice.id));
  info = structuredClone(base); calls = [];
  mcp = () => json({ jsonrpc: '2.0', id: 1, result: { tools: [{ name: 'night_look' }, { name: 'night_wait' }] } });
  vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const path = new URL(String(input), window.location.href).pathname;
    const body = init?.body ? JSON.parse(String(init.body)) : undefined;
    // Not the page's own POST logs/ui: it leaves a moment after a notice, also one of an earlier test.
    if (!path.endsWith('/logs/ui')) calls.push({ path, method: init?.method ?? 'GET', body, headers: new Headers(init?.headers), credentials: init?.credentials });
    if (path === '/night/mcp') return mcp();
    if (path === '/api/connect/token') return json({ scope: body.scope, token: 'nightagent_w_new', tokens: { ...info.tokens, [body.scope]: true } });
    if (path === '/api/connect/revoke') return json({ scope: body.scope, tokens: { ...info.tokens, [body.scope]: false } });
    if (path === '/api/connect/hook') return json({ outcome: { at: '2026-01-02T03:04:05Z', event: 'run_finished', ok: false, test: true, text: 'The address answered 404', duration_ms: 3 }, output: '' });
    return json(info);
  }));
});
afterEach(() => vi.unstubAllGlobals());

function show(more: Record<string, unknown> = {}) {
  const onchange = vi.fn();
  const view = render(ConnectSettings, { values, changed: new Set<string>(), environment: {}, onchange, ...more });
  return { onchange, ...view };
}

describe('Connect an AI', () => {
  it('shows the address, what a session sees and the commands with a placeholder', async () => {
    show();
    expect(await screen.findByText(/\/night\/mcp$/, { selector: 'span.font-mono' })).toBeVisible();
    const tools = screen.getByRole('list', { name: 'Tools' });
    expect(within(tools).getByText('night_look')).toBeVisible();
    expect(within(tools).getByText('Read and change only')).toBeVisible();
    expect(screen.getByLabelText('the command for Claude Code')).toHaveTextContent('--header "Authorization: Bearer YOUR_TOKEN"');
    expect(screen.queryByText(/This page has no login/)).toBeNull();
  });

  it('makes a first token at once and shows it only here', async () => {
    const user = userEvent.setup();
    show();
    await user.click(await screen.findByRole('button', { name: 'Make a token: Read' }));
    expect(await screen.findByLabelText('the new token')).toHaveTextContent('nightagent_w_new');
    expect(screen.getByLabelText('the command for Claude Code')).toHaveTextContent('Bearer nightagent_w_new');
    expect(screen.getByLabelText('the command for A .mcp.json file')).not.toHaveTextContent('nightagent_w_new');
    expect(screen.getByRole('button', { name: 'Make a new token: Read' })).toBeVisible();
    await user.click(screen.getByRole('button', { name: 'Test' }));
    expect(await screen.findByText(/It works\. .* 2 tools: night_look, night_wait/)).toBeVisible();
    const test = calls.find((call) => call.path === '/night/mcp');
    expect(test?.headers.get('Authorization')).toBe('Bearer nightagent_w_new');
    expect(test?.credentials).toBe('omit');
  });

  it('asks before it replaces or takes back a token in use', async () => {
    const user = userEvent.setup();
    show();
    await user.click(await screen.findByRole('button', { name: 'Make a new token: Read and change' }));
    await user.click(within(screen.getByRole('alertdialog')).getByRole('button', { name: 'Keep it' }));
    expect(calls.some((call) => call.method === 'POST')).toBe(false);
    await user.click(screen.getByRole('button', { name: 'Take back the token: Read and change' }));
    await user.click(within(screen.getByRole('alertdialog', { name: 'Take back this token?' })).getByRole('button', { name: 'Take back' }));
    expect(await screen.findByRole('button', { name: 'Make a token: Read and change' })).toBeVisible();
    expect(calls.filter((call) => call.method === 'POST')).toMatchObject([{ path: '/api/connect/revoke', body: { scope: 'write' } }]);
  });

  it('asks when another tab made a token meanwhile', async () => {
    const user = userEvent.setup();
    show();
    const make = await screen.findByRole('button', { name: 'Make a token: Read' });
    info.tokens.read = true;
    vi.mocked(fetch).mockResolvedValueOnce(json({ code: 'exists', error: 'There is a token of this kind already.' }, 409));
    await user.click(make);
    const question = await screen.findByRole('alertdialog', { name: 'Make a new token?' });
    expect(screen.queryByLabelText('the new token')).toBeNull();
    await user.click(within(question).getByRole('button', { name: 'Make a new token' }));
    expect(await screen.findByLabelText('the new token')).toHaveTextContent('nightagent_w_new');
    expect(calls.filter((call) => call.method === 'POST').at(-1)?.body).toEqual({ scope: 'read', replace: true });
  });

  it('warns without a login, and locks what the environment sets', async () => {
    info.login = false; info.environment = { write: 'NIGHTAGENT_MCP_WRITE_TOKEN_SHA256' };
    show({ environment: { 'mcp.enabled': 'NIGHTAGENT_MCP_ENABLED' } });
    expect(await screen.findByText(/This page has no login/)).toBeVisible();
    expect(screen.getByText('NIGHTAGENT_MCP_WRITE_TOKEN_SHA256')).toBeVisible();
    expect(screen.queryByRole('button', { name: /token: Read and change/ })).toBeNull();
    expect(screen.getByRole('switch', { name: 'Let AI sessions connect' })).toBeDisabled();
  });

  it('says what is wrong with a token, also when a proxy asks for a login', async () => {
    const user = userEvent.setup();
    show();
    await user.type(await screen.findByLabelText('Test a token'), 'nightagent_r_old');
    mcp = () => json('Send the access token as Authorization: Bearer.', 401);
    await user.click(screen.getByRole('button', { name: 'Test' }));
    expect(await screen.findByText('NightAgent does not know this token.')).toBeVisible();
    mcp = () => json('<h1>Sign in</h1>', 401);
    await user.click(screen.getByRole('button', { name: 'Test' }));
    expect(await screen.findByText(/must let this address through/)).toBeVisible();
    mcp = () => json('MCP is switched off.', 404);
    await expect(tryToken('http://localhost/night/mcp', 'x')).rejects.toThrow('MCP is switched off.');
  });

  it('hands switches to the form and reads again after a save', async () => {
    const user = userEvent.setup();
    const { onchange, rerender } = show({ changed: new Set(['mcp.enabled']) });
    await user.click(await screen.findByRole('switch', { name: 'Let AI sessions connect' }));
    expect(onchange).toHaveBeenCalledWith('mcp.enabled', false);
    await user.click(screen.getByRole('switch', { name: 'Helper model' }));
    expect(onchange).toHaveBeenCalledWith('mcp.assistant', false);
    const reads = () => calls.filter((call) => call.path === '/api/connect').length;
    expect(reads()).toBe(1);
    await rerender({ changed: new Set<string>() });
    await waitFor(() => expect(reads()).toBe(2));
  });

  it('shows why it cannot be read and tries again', async () => {
    const user = userEvent.setup();
    vi.mocked(fetch).mockResolvedValueOnce(json({ error: 'offline' }, 500));
    show();
    expect(await screen.findByRole('alert')).toHaveTextContent('offline');
    await user.click(screen.getByRole('button', { name: 'Try again' }));
    expect(await screen.findByRole('list', { name: 'Access tokens' })).toBeVisible();
  });
});

describe('Hooks', () => {
  const tell = { id: 'tell', events: ['run_finished'], url: 'https://example.com/hook' };

  it('adds a webhook to the form after checking it', async () => {
    const user = userEvent.setup();
    const { onchange } = show({ values: { ...values, hooks: [tell] } });
    await user.click(await screen.findByRole('button', { name: 'Add hook' }));
    const form = screen.getByRole('form', { name: 'New hook' });
    expect(within(form).queryByRole('radio')).toBeNull();
    await user.type(within(form).getByLabelText('Name'), 'tell');
    await user.click(within(form).getByRole('button', { name: 'Add' }));
    expect(within(form).getByRole('alert')).toHaveTextContent('There is a hook tell already.');
    await user.type(within(form).getByLabelText('Name'), '-two');
    await user.type(within(form).getByLabelText('Address'), 'https://example.com/two');
    await user.click(within(form).getByRole('button', { name: 'A step failed' }));
    await user.click(within(form).getByRole('button', { name: 'Add' }));
    expect(onchange).toHaveBeenCalledWith('mcp.hooks', [tell, { id: 'tell-two', events: ['step_failed', 'run_finished'], url: 'https://example.com/two' }]);
  });

  it('takes a command as lines where the host allows commands', async () => {
    const user = userEvent.setup();
    info.hook_commands = true;
    const { onchange } = show();
    await user.click(await screen.findByRole('button', { name: 'Add hook' }));
    await user.type(screen.getByLabelText('Name'), 'say');
    await user.click(screen.getByRole('radio', { name: 'Run a command' }));
    await user.type(screen.getByLabelText('Command, one argument on each line'), '/usr/bin/say{enter}a b{enter}{{message}');
    await user.click(screen.getByRole('button', { name: 'Add' }));
    expect(onchange).toHaveBeenCalledWith('mcp.hooks', [{ id: 'say', events: ['run_finished'], command: ['/usr/bin/say', 'a b', '{message}'] }]);
  });

  it('switches off, tests and removes a hook, and shows its last delivery', async () => {
    const user = userEvent.setup();
    info.hooks = [{ id: 'tell', last: { at: '2026-01-02T03:04:05Z', event: 'run_finished', ok: true, text: 'The address answered 200', duration_ms: 12 } }];
    displayZone.set('Asia/Tokyo');
    const { onchange } = show({ values: { ...values, hooks: [tell] } });
    expect(await screen.findByText('Last told 2 Jan 12:04 GMT+9: The address answered 200.')).toBeVisible();
    displayZone.set(undefined);
    await user.click(screen.getByRole('switch', { name: 'Hook tell' }));
    expect(onchange).toHaveBeenLastCalledWith('mcp.hooks', [{ ...tell, off: true }]);
    await user.click(screen.getByRole('button', { name: 'Test hook tell' }));
    expect(await screen.findByText('The address answered 404.')).toBeVisible();
    await user.click(screen.getByRole('button', { name: 'Remove hook tell' }));
    expect(onchange).toHaveBeenLastCalledWith('mcp.hooks', []);
  });

  it('does not test unsaved hooks, says why a command does not run and shows a refusal', async () => {
    show({ values: { ...values, hooks: [{ id: 'say', off: true, events: ['step_finished'], step: 'a.md', command: ['/usr/bin/say', 'x'] }] }, changed: new Set(['mcp.hooks']), refused: { key: 'mcp.hooks', text: 'mcp.hooks: say is wrong' } });
    expect(await screen.findByRole('button', { name: 'Test hook say' })).toBeDisabled();
    expect(screen.getByText('Save before testing.')).toBeVisible();
    expect(screen.getByText(/It does not run, because commands are not allowed/)).toBeVisible();
    expect(screen.getByRole('alert')).toHaveTextContent('mcp.hooks: say is wrong');
    expect(screen.getByRole('switch', { name: 'Hook say' })).toHaveAttribute('aria-checked', 'false');
  });
});

describe('connect helpers', () => {
  it('knows which addresses are readable on the way', () => {
    expect(readableOnTheWay('http://192.0.2.7:8080/mcp')).toBe(true);
    for (const url of ['https://night.example.com/mcp', 'http://localhost:1/mcp', 'http://127.0.0.1/mcp', 'http://[::1]:8080/mcp']) expect(readableOnTheWay(url), url).toBe(false);
  });
  it('keeps the token out of everything but the command that needs it', () => {
    const withToken = recipes('https://night.example.com/mcp', 'nightagent_r_x').filter((recipe) => recipe.text.includes('nightagent_r_x'));
    expect(withToken.map((recipe) => recipe.id)).toEqual(['http']);
  });
  it('checks a hook before it goes into the form', () => {
    const good = { id: 'a', events: ['step_done'], url: 'https://example.com' };
    expect(hookProblem(good, [])).toBe('');
    expect(hookProblem({ ...good, id: 'A' }, [])).toMatch(/small letter/);
    expect(hookProblem({ ...good, events: [] }, [])).toMatch(/at least one event/);
    expect(hookProblem({ ...good, url: 'ftp://example.com' }, [])).toMatch(/http/);
    expect(hookProblem({ ...good, url: 'nowhere' }, [])).toMatch(/http/);
    expect(hookProblem({ id: 'a', events: ['step_done'], command: [] }, [])).toMatch(/program/);
    expect(argumentLines(' a \n\n b c ')).toEqual(['a', 'b c']);
  });
});
