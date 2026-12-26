export type Scope = 'read' | 'write';
export type Hook = { id: string; off?: boolean; events: string[]; run?: string; step?: string; command?: string[]; url?: string; timeout?: string };
export type HookOutcome = { at: string; event: string; ok: boolean; test?: boolean; text: string; duration_ms: number };
export type ConnectInfo = {
  enabled: boolean; path: string; login: boolean; instructions: string; events: string[]; hook_commands: boolean;
  tokens: Record<Scope, boolean>; environment: Partial<Record<Scope, string>>;
  tools: Array<{ name: string; title: string; about: string; writes: boolean; hidden: boolean }>;
  hooks: Array<{ id: string; last: HookOutcome | null }>;
  assistant_model?: string; assistant_problem?: string;
};

export const scopes: Array<{ id: Scope; title: string; text: string }> = [
  { id: 'read', title: 'Read', text: 'Look at runs, answers and reports, and wait for them.' },
  { id: 'write', title: 'Read and change', text: 'Also add and remove prompts, and start, pause, resume or cancel, each after a plan.' }
];

export const placeholder = 'YOUR_TOKEN';

/** The address of the endpoint as this browser reaches NightAgent. */
export function endpointURL(path: string, origin: string = window.location.origin) { return `${origin}${path}`; }

/** Whether the token would travel readable: plain http to another computer. */
export function readableOnTheWay(url: string) {
  const { protocol, hostname } = new URL(url);
  return protocol === 'http:' && !/^(localhost|127(\.\d+){3}|\[::1\])$/.test(hostname);
}

export function recipes(url: string, token: string) {
  const file = '~/.nightagent-token';
  return [
    { id: 'http', title: 'Claude Code', note: 'Run this on the computer where the session runs. Add --scope user to have it in every project.', text: `claude mcp add --transport http nightagent ${url} --header "Authorization: Bearer ${token}"` },
    { id: 'json', title: 'A .mcp.json file', note: 'For a project that others share. The token stays out of the file: each person sets NIGHTAGENT_TOKEN.', text: JSON.stringify({ mcpServers: { nightagent: { type: 'http', url, headers: { Authorization: 'Bearer ${NIGHTAGENT_TOKEN}' } } } }, null, 2) },
    { id: 'stdio', title: 'As a local command', note: `For a client that only starts commands. It needs the nightagent program there, and the token in ${file}.`, text: `claude mcp add nightagent -- nightagent mcp --url ${url} --token-file ${file}` },
    { id: 'channel', title: 'Events pushed into a session', note: 'A Claude Code channel, which is a research preview. Add the command above with --channel, then start Claude Code this way.', text: `claude mcp add nightagent-events -- nightagent mcp --channel --url ${url} --token-file ${file}\nclaude --dangerously-load-development-channels server:nightagent-events` }
  ];
}

type Fetcher = typeof fetch;

/** Asks the endpoint for its tools the way a session does, without this page's own login. */
export async function tryToken(url: string, token: string, fetcher: Fetcher = fetch): Promise<string[]> {
  const version = '2026-07-28';
  const response = await fetcher(url, {
    method: 'POST', credentials: 'omit', cache: 'no-store',
    headers: { Authorization: `Bearer ${token.trim()}`, 'Content-Type': 'application/json', Accept: 'application/json, text/event-stream', 'MCP-Protocol-Version': version, 'Mcp-Method': 'tools/list' },
    body: JSON.stringify({ jsonrpc: '2.0', id: 1, method: 'tools/list', params: { _meta: { 'io.modelcontextprotocol/protocolVersion': version, 'io.modelcontextprotocol/clientCapabilities': {} } } })
  });
  const text = await response.text();
  if (response.status === 401) throw new Error(text.startsWith('Send the access token') ? 'NightAgent does not know this token.' : 'Something in front of NightAgent asked for a login. It must let this address through.');
  let body: { result?: { tools?: Array<{ name: string }> }; error?: { message?: string } } | null;
  try { body = JSON.parse(text); } catch { body = null; }
  if (!response.ok || !body?.result?.tools) throw new Error(body?.error?.message || text.trim().slice(0, 200) || `The address answered ${response.status}.`);
  return body.result.tools.map((tool) => tool.name);
}

const eventWords: Record<string, string> = {
  step_finished: 'A step ended', step_done: 'A step is done', step_failed: 'A step failed', limit_hit: 'A usage limit was hit',
  run_started: 'A run began', run_finished: 'A run finished', start_failed: 'A run could not start', report_ready: 'A report is ready'
};
export function eventLabel(name: string) { return eventWords[name] ?? name; }

/** One argument on each line, so that nobody has to quote. */
export function argumentLines(text: string) { return text.split('\n').map((line) => line.trim()).filter(Boolean); }

/** What is wrong with a new hook, or ''. The service checks everything again on Save. */
export function hookProblem(hook: Hook, others: Hook[]) {
  if (!/^[a-z][a-z0-9-]{0,31}$/.test(hook.id)) return 'The name needs a small letter first, then small letters, digits or hyphens.';
  if (others.some((other) => other.id === hook.id)) return `There is a hook ${hook.id} already.`;
  if (!hook.events.length) return 'Choose at least one event.';
  if (hook.command) return hook.command.length ? '' : 'Write the program and its arguments.';
  try { return /^https?:$/.test(new URL(hook.url ?? '').protocol) ? '' : 'The address must begin with http:// or https://.'; }
  catch { return 'The address must begin with http:// or https://.'; }
}
