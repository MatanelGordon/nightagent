import type { Model, ModelField, ModelList, ModelMutation } from '../../lib/models';

export const MASK = '••••••••';

export const fields: ModelField[] = [
  { key: 'url', label: 'URL', help: 'Include http:// or https:// and any API base path.', type: 'url', default: '', required: true },
  { key: 'model', label: 'Model ID', help: 'The name the endpoint expects, such as qwen/qwen3.', type: 'text', default: '', required: true },
  { key: 'token', label: 'Token', help: 'Leave empty when no bearer credential is needed. A saved secret stays masked.', type: 'text', default: '', secret: true },
  { key: 'context_window', label: 'Context window', help: 'Tokens available to input and output together.', type: 'number', unit: 'tokens', default: 64000 },
  { key: 'reserved_output', label: 'Reserved output', help: 'Tokens held back for the response.', type: 'number', default: 4096 },
  { key: 'reasoning_effort', label: 'Reasoning effort', help: 'Empty uses the provider default.', type: 'choice', choices: ['', 'low', 'medium', 'high'], default: '' },
  { key: 'temperature', label: 'Temperature', help: 'From 0 to 2.', type: 'decimal', default: 0.2 },
  { key: 'request_timeout', label: 'Request timeout', help: 'How long one call may take.', type: 'duration', default: '2m' },
  { key: 'chars_per_token', label: 'Characters per token', help: 'Used to estimate prompt size before sending.', type: 'decimal', default: 3 },
  { key: 'extra_headers', label: 'Extra headers', help: 'Sent with every request to this model, such as a key or a tenant for a gateway.', type: 'headers', default: {}, secret: true },
  { key: 'extra_body', label: 'Extra body (JSON)', help: 'A JSON object merged into every chat request, such as {"top_k": 20}.', type: 'json', default: '' }
];

export const night: Model = {
  id: 'night-qwen', kind: 'openai', name: 'Night Qwen', uses: ['report', 'logs', 'settings'], builtin: false, environment: {},
  fields: { url: 'http://vllm.example:8000/v1', model: 'qwen/qwen3', token: MASK, context_window: 64000, reserved_output: 4096, reasoning_effort: '', temperature: 0.2, request_timeout: '2m0s', chars_per_token: 3, extra_headers: {}, extra_body: '' }
};

export const lab: Model = {
  id: 'lab', kind: 'openai', name: 'Lab', uses: [], builtin: false, environment: {},
  fields: { url: 'https://openrouter.example/api/v1', model: 'vendor/lab', token: MASK, context_window: 32000, reserved_output: 2048, reasoning_effort: 'medium', temperature: 0.4, request_timeout: '45s', chars_per_token: 3.2, extra_headers: {}, extra_body: '' }
};

export function modelList(items: Model[] = [night, lab]): ModelList {
  return {
    etag: '"models-one"', saved_in: '/srv/nightagent/config/nightagent.yaml',
    kinds: [{ name: 'openai', label: 'OpenAI-compatible endpoint', fields }],
    uses: [{ name: 'report', label: 'Report generation' }, { name: 'logs', label: 'Activity inquiry' }, { name: 'settings', label: 'Settings assistant' }], items
  };
}

export function json(value: unknown, status = 200): Response {
  return new Response(JSON.stringify(value), { status, headers: { 'Content-Type': 'application/json' } });
}

export function modelService(initial: Model[] = [night, lab]) {
  type Handler = () => Response | Promise<Response>;
  const state = {
    list: modelList(initial.map((item) => structuredClone(item))),
    requests: [] as Array<{ method: string; path: string; body: Record<string, unknown>; etag: string }>,
    once: {} as Record<string, Handler[]>
  };
  const fetcher = async (input: RequestInfo | URL, init: RequestInit = {}) => {
    const path = new URL(String(input), 'http://night.test').pathname.replace(/^.*\/api\//, '');
    const method = init.method ?? 'GET';
    const body = init.body ? JSON.parse(String(init.body)) as Record<string, unknown> : {};
    state.requests.push({ method, path, body, etag: new Headers(init.headers).get('If-Match') ?? '' });
    const handler = state.once[`${method} ${path}`]?.shift();
    if (handler) return handler();
    if (method === 'GET' && path === 'models') return json(state.list);
    if (method === 'POST' && path === 'models/test') return json({ ok: true, message: 'The model answered successfully.', latency_ms: 42, test_id: 'model-pass' });
    if ((method === 'POST' && path === 'models') || (method === 'PUT' && path.startsWith('models/'))) {
      const draft = body as unknown as Omit<Model, 'builtin' | 'environment'>;
      const before = state.list.items.find((item) => item.id === draft.id);
      const moved = state.list.uses.flatMap((use) => draft.uses.includes(use.name)
        ? state.list.items.filter((item) => item.id !== draft.id && item.uses.includes(use.name)).map((item) => ({ use: use.name, from: item.id })) : []);
      state.list.items = state.list.items.map((item) => ({ ...item, uses: item.id === draft.id ? draft.uses : item.uses.filter((use) => !draft.uses.includes(use)) }));
      const item: Model = { ...draft, builtin: before?.builtin ?? false, environment: before?.environment ?? {} };
      if (before) state.list.items = state.list.items.map((entry) => entry.id === item.id ? item : entry);
      else state.list.items = [...state.list.items, item];
      state.list.etag = '"models-two"';
      return json({ item, items: state.list.items, etag: state.list.etag, moved } satisfies ModelMutation, before ? 200 : 201);
    }
    if (method === 'DELETE' && path.startsWith('models/')) {
      const id = decodeURIComponent(path.slice('models/'.length));
      state.list.items = state.list.items.filter((item) => item.id !== id);
      state.list.etag = '"models-two"';
      return json({ items: state.list.items, etag: state.list.etag, moved: [] } satisfies ModelMutation);
    }
    return json({ error: 'Unexpected request.', code: 'not_found' }, 404);
  };
  return { state, fetcher };
}
