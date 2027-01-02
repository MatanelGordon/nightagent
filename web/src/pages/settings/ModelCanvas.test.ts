import { readFileSync } from 'node:fs';
import { resolve as resolvePath } from 'node:path';
import { fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import { get } from 'svelte/store';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { dismiss, notices, notify } from '../../lib/notices';
import ModelCanvas from './ModelCanvas.svelte';
import ModelsSettings from './ModelsSettings.svelte';
import { modelCanvasLayout } from './model-canvas';
import { json, lab, modelList, modelService, night } from './model-test-data';
import { modelDraft } from './model-utils';

const canvasSource = readFileSync(resolvePath(process.cwd(), 'src/pages/settings/ModelCanvas.svelte'), 'utf8');
const nodeSource = readFileSync(resolvePath(process.cwd(), 'src/pages/settings/ModelNode.svelte'), 'utf8');
const iconSource = readFileSync(resolvePath(process.cwd(), 'src/lib/ui/IconSprite.svelte'), 'utf8');

let server: ReturnType<typeof modelService>;
let observed: Map<Element, { callback: ResizeObserverCallback; observer: ResizeObserver }>;

beforeEach(() => {
  get(notices).forEach((notice) => dismiss(notice.id));
  server = modelService();
  observed = new Map();
  vi.stubGlobal('fetch', server.fetcher);
  vi.stubGlobal('ResizeObserver', class {
    constructor(private callback: ResizeObserverCallback) {}
    observe(target: Element) { observed.set(target, { callback: this.callback, observer: this as unknown as ResizeObserver }); }
    unobserve() {}
    disconnect() {}
  });
  vi.stubGlobal('DOMMatrixReadOnly', class { m22 = 1; });
});
afterEach(() => vi.unstubAllGlobals());

async function canvas(expectNodes = true) {
  const view = render(ModelsSettings, { view: 'canvas' });
  if (!expectNodes) { await screen.findByText('No LLM models'); return view; }
  await screen.findByLabelText('LLM models canvas');
  let nodes: Element[] = [];
  await waitFor(() => {
    nodes = [...document.querySelectorAll('.svelte-flow__node')];
    expect(nodes.length).toBeGreaterThan(0);
    expect(nodes.every((node) => observed.has(node))).toBe(true);
  });
  for (const node of nodes) {
    const layout = modelCanvasLayout(0);
    const size = node.classList.contains('svelte-flow__node-model') ? layout.model : layout.use;
    Object.defineProperties(node, {
      offsetWidth: { configurable: true, value: size.width },
      offsetHeight: { configurable: true, value: size.height }
    });
  }
  const measurement = observed.get(nodes[0])!;
  measurement.callback(nodes.map((target) => ({ target } as ResizeObserverEntry)), measurement.observer);
  await waitFor(() => expect(nodes[0]).toHaveStyle({ visibility: 'visible' }));
  return view;
}

async function connect(from: string, to: string) {
  const first = screen.getByRole('button', { name: `Connect ${from}` });
  const second = screen.getByRole('button', { name: `Connect ${to}` });
  await fireEvent.click(first);
  Object.defineProperty(document, 'elementFromPoint', { configurable: true, value: () => second });
  await fireEvent.click(second);
}

describe('the LLM model canvas component', () => {
  it('saves a connection once with only uses changed and keeps the masked token', async () => {
    server.state.list.items = [{ ...night, uses: ['report'] }, lab];
    await canvas();

    await connect('Lab', 'Activity inquiry');

    await waitFor(() => expect(server.state.requests.filter(({ method }) => method === 'PUT')).toHaveLength(1));
    const request = server.state.requests.find(({ method }) => method === 'PUT')!;
    expect(request).toMatchObject({ path: 'models/lab', etag: '"models-one"' });
    expect(request.body).toEqual({ ...modelDraft(lab), uses: ['logs'], fields: { ...lab.fields, token: '••••••••' } });
    expect(get(notices)).toEqual(expect.arrayContaining([
      expect.objectContaining({ tone: 'success', text: 'Activity inquiry now goes to Lab.' })
    ]));
  });

  it('draws the pending arrow and blocks another save until the server answers', async () => {
    let release!: () => void;
    const response = new Promise<Response>((resolve) => { release = () => resolve(json({ ...server.state.list, moved: [] })); });
    server.state.once['PUT models/lab'] = [() => response];
    server.state.list.items = [{ ...night, uses: ['report'] }, lab];
    await canvas();

    await connect('Lab', 'Activity inquiry');
    const pending = await waitFor(() => {
      const edge = document.querySelector<SVGGElement>('[data-id="use:lab:logs"]');
      expect(edge).toBeInTheDocument();
      return edge!;
    });
    expect(pending).toHaveClass('model-edge-pending');
    expect(pending).not.toHaveAttribute('tabindex');
    await connect('Night Qwen', 'Activity inquiry');
    expect(server.state.requests.filter(({ method }) => method === 'PUT')).toHaveLength(1);
    release();
  });

  it('shows a failed save notice after the page is gone', async () => {
    let release!: () => void;
    const response = new Promise<Response>((resolve) => {
      release = () => resolve(json({ error: 'The settings file is not writable.', code: 'save_failed' }, 500));
    });
    server.state.once['PUT models/lab'] = [() => response];
    server.state.list.items = [{ ...night, uses: ['report'] }, lab];
    const view = await canvas();

    await connect('Lab', 'Activity inquiry');
    view.unmount();
    release();

    await waitFor(() => expect(get(notices)).toEqual(expect.arrayContaining([
      expect.objectContaining({ tone: 'error', key: 'action:model-canvas', text: 'The model connection was not saved. Draw it again.' })
    ])));
  });

  it('refits when a model is added', async () => {
    const props = { list: modelList([night, lab]), pending: null, onopen: vi.fn(), onchange: vi.fn(), onlocked: vi.fn() };
    const view = render(ModelCanvas, props);
    const first = await waitFor(() => {
      const flow = view.container.querySelector('.svelte-flow');
      expect(flow).toBeInTheDocument();
      return flow;
    });

    await view.rerender({ ...props, list: modelList([night, lab, { ...lab, id: 'third', name: 'Third' }]) });

    await waitFor(() => expect(view.container.querySelector('.svelte-flow')).not.toBe(first));
  });

  it('restores saved arrows and shows one keyed notice when a save is refused', async () => {
    server.state.list.items = [{ ...night, uses: ['report'] }, lab];
    server.state.once['PUT models/lab'] = [() => json({ error: 'The settings file is not writable.', code: 'save_failed' }, 500)];
    await canvas();

    await connect('Lab', 'Report generation');

    expect(await screen.findByRole('group', { name: 'Report generation from Night Qwen' })).toBeVisible();
    expect(screen.queryByRole('group', { name: 'Report generation from Lab' })).toBeNull();
    expect(get(notices)).toEqual(expect.arrayContaining([
      expect.objectContaining({ tone: 'error', key: 'action:model-canvas', text: 'The model connection was not saved. Draw it again.' })
    ]));
  });

  it('reads the list again after a revision conflict and asks for a fresh connection', async () => {
    server.state.list.items = [{ ...night, uses: ['report'] }, lab];
    server.state.once['PUT models/lab'] = [() => {
      server.state.list = { ...server.state.list, etag: '"models-two"', items: [{ ...night, name: 'Night elsewhere', uses: ['report'] }, lab] };
      return json({ error: 'The models changed elsewhere.', code: 'revision_changed' }, 412);
    }];
    await canvas();

    await connect('Lab', 'Report generation');

    expect(await screen.findByRole('button', { name: /Open Night elsewhere/ })).toBeVisible();
    expect(get(notices)).toEqual(expect.arrayContaining([
      expect.objectContaining({ tone: 'error', key: 'action:model-canvas', text: 'The models were changed elsewhere. Draw the connection again.' })
    ]));
  });

  it('removes a selected arrow by its button and by Delete', async () => {
    const first = await canvas();
    const arrow = await screen.findByRole('group', { name: 'Report generation from Night Qwen' });
    expect(arrow).toHaveAttribute('tabindex', '0');
    await fireEvent.click(arrow);
    await fireEvent.click(screen.getByRole('button', { name: 'Remove Report generation from Night Qwen' }));
    await waitFor(() => expect(server.state.requests.find(({ method }) => method === 'PUT')?.body.uses).toEqual(['logs', 'settings']));

    first.unmount();
    server = modelService();
    vi.stubGlobal('fetch', server.fetcher);
    await canvas();
    const logs = await screen.findByRole('group', { name: 'Activity inquiry from Night Qwen' });
    await fireEvent.click(logs);
    await fireEvent.keyDown(logs, { key: 'Delete' });
    await waitFor(() => expect(server.state.requests.find(({ method }) => method === 'PUT')?.body.uses).toEqual(['report', 'settings']));
  });

  it('opens the existing sheet from a node and shows the list empty state without a canvas', async () => {
    const first = await canvas();
    await fireEvent.click(await screen.findByRole('button', { name: /Open Night Qwen.*night-qwen.*Used for/ }));
    expect(screen.getByRole('dialog', { name: 'Edit Night Qwen' })).toBeVisible();

    first.unmount();
    server = modelService([]);
    vi.stubGlobal('fetch', server.fetcher);
    await canvas(false);
    expect(await screen.findByText('No LLM models')).toBeVisible();
    expect(screen.queryByLabelText('LLM models canvas')).toBeNull();
  });

  it('shows the variable and sends no request when either side is locked', async () => {
    server.state.list.items = [
      { ...night, uses: ['report'], environment: { uses: 'VLLM_URL' } },
      { ...lab, environment: { uses: 'NIGHTAGENT_MODEL_LAB_USES' } }
    ];
    await canvas();

    await connect('Lab', 'Activity inquiry');
    expect(get(notices)[0]).toMatchObject({ tone: 'info', text: 'Set by NIGHTAGENT_MODEL_LAB_USES.' });
    expect(screen.queryByRole('group', { name: 'Activity inquiry from Lab' })).toBeNull();
    await connect('Night Qwen', 'Activity inquiry');
    expect(get(notices)[0]).toMatchObject({ tone: 'info', text: 'Set by VLLM_URL.' });
    expect(server.state.requests.some(({ method }) => method === 'PUT')).toBe(false);
    expect(document.querySelectorAll('.svelte-flow__edge')).toHaveLength(1);
    expect(screen.getByText('Report generation').closest('.model-canvas-node')).toHaveAttribute('title', 'Set by VLLM_URL.');
  });

  it('does not add another arrow for an existing connection', async () => {
    await canvas();

    await connect('Night Qwen', 'Report generation');

    expect(document.querySelectorAll('.svelte-flow__edge')).toHaveLength(3);
    expect(server.state.requests.some(({ method }) => method === 'PUT')).toBe(false);
  });

  it('does not present saved arrows as usable while another connection is saving', async () => {
    let release!: () => void;
    server.state.once['PUT models/lab'] = [() => new Promise<Response>((resolve) => {
      release = () => resolve(json({ ...server.state.list, moved: [] }));
    })];
    server.state.list.items = [{ ...night, uses: ['report'] }, lab];
    await canvas();

    await connect('Lab', 'Activity inquiry');

    const saved = screen.getByRole('group', { name: 'Report generation from Night Qwen' });
    expect(saved).not.toHaveAttribute('tabindex');
    expect(saved).not.toHaveClass('selectable');
    expect(screen.queryByRole('button', { name: 'Remove Report generation from Night Qwen' })).toBeNull();
    release();
  });

  it('clears a canvas action error after a successful list save', async () => {
    server.state.list.items = [{ ...night, uses: ['report'] }, lab];
    server.state.once['PUT models/lab'] = [() => json({ error: 'The settings file is not writable.', code: 'save_failed' }, 500)];
    const view = await canvas();
    await connect('Lab', 'Activity inquiry');
    await waitFor(() => expect(get(notices).some(({ key }) => key === 'action:model-canvas')).toBe(true));

    await view.rerender({ view: 'list' });
    await fireEvent.click(await screen.findByRole('button', { name: 'Edit Lab' }));
    const sheet = screen.getByRole('dialog', { name: 'Edit Lab' });
    const name = within(sheet).getByRole('textbox', { name: 'Name' });
    await fireEvent.input(name, { target: { value: 'Lab saved' } });
    await fireEvent.click(within(sheet).getByRole('button', { name: 'Save' }));

    await waitFor(() => expect(get(notices).some(({ key }) => key === 'action:model-canvas')).toBe(false));
  });

  it('clears a canvas action error when a save succeeds after the page is gone', async () => {
    let release!: () => void;
    server.state.once['PUT models/lab'] = [() => new Promise<Response>((resolve) => {
      release = () => resolve(json({ ...server.state.list, moved: [] }));
    })];
    server.state.list.items = [{ ...night, uses: ['report'] }, lab];
    notify({ tone: 'error', text: 'Old canvas error.', key: 'action:model-canvas' });
    const view = await canvas();
    await connect('Lab', 'Activity inquiry');

    view.unmount();
    release();

    await waitFor(() => expect(get(notices).some(({ key }) => key === 'action:model-canvas')).toBe(false));
  });

  it('uses real node sizes, a dot-sized handle hit target, resize refits, and the shared lock symbol', () => {
    expect(canvasSource).toContain('bind:clientHeight={height}');
    expect(canvasSource).toContain('minZoom={wideModelCanvas(width) ? 0.35 : 1}');
    expect(canvasSource).toContain("fitPadding={'2%'}");
    expect(canvasSource).toMatch(/\.model-handle\) \{[^}]*width: 14px[^}]*height: 14px/);
    expect(canvasSource).toMatch(/\.model-handle::before\) \{[^}]*inset: -9px/);
    expect(nodeSource).not.toContain('data.wide');
    expect(iconSource).toContain('id="i-lock"');
  });
});
