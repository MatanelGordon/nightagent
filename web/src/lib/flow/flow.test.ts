import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import ChainGraph from './ChainGraph.svelte';
import ChainNodeView from './ChainNode.svelte';
import { CHAIN_NODE_SIZE } from './dimensions';
import FlowCanvas from './FlowCanvas.svelte';
import type { ChainNode } from './types';

const nodes: ChainNode[] = [
  { id: 'one', lane: 'a', order: 0, label: '1a-budget.md', state: 'done', attempts: 1, maxAttempts: 3, duration: '6m 48s', href: '#step/run/1a-budget.md', logHref: '#step/run/1a-budget.md', reportHref: '#report/run/1a-budget.md', selectable: true },
  { id: 'two', lane: 'a', order: 1, label: '2a-follow-up.md', state: 'running', summary: 'resumed after a usage limit', attempts: 1, maxAttempts: 3 }
];
const frameSource = readFileSync(resolve(process.cwd(), 'src/lib/flow/FlowFrame.svelte'), 'utf8');
const graphSource = readFileSync(resolve(process.cwd(), 'src/lib/flow/ChainGraph.svelte'), 'utf8');

afterEach(() => vi.unstubAllGlobals());

describe('chain flow components', () => {
  it('restores a usable ResizeObserver after a test removes its stub', () => {
    vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} });
    vi.unstubAllGlobals();

    expect(typeof ResizeObserver).toBe('function');
    expect(() => new ResizeObserver(() => undefined)).not.toThrow();
  });

  it('fills its container with one step and with many, and adds 100 pixels of height only when it is tall', () => {
    vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} });
    const canvasStyle = (shown: ChainNode[], tall?: boolean) => {
      const view = render(FlowCanvas, { label: 'Run', nodes: shown, lanes: [{ id: 'a', label: 'Chain a' }], edges: [], tall });
      const { width, height } = view.container.querySelector<HTMLElement>('[data-flow-canvas]')!.style;
      view.unmount();
      return { width, height: Number.parseFloat(height) };
    };
    const many = Array.from({ length: 12 }, (_, order) => ({ ...nodes[0], id: String(order), order }));
    const regular = canvasStyle(nodes.slice(0, 1));

    expect(regular.width).toBe('100%');
    expect(canvasStyle(many)).toEqual(regular);
    expect(canvasStyle(nodes, true)).toEqual({ width: '100%', height: regular.height + 100 });
  });

  it('fits the graph again when it gets another column or chain, and keeps it for anything else', async () => {
    vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} });
    const lanes = [{ id: 'a', label: 'Chain a' }];
    const view = render(FlowCanvas, { label: 'Queue', nodes: nodes.slice(0, 1), lanes, edges: [] });
    const canvas = () => view.container.querySelector('[data-flow-canvas]');

    const first = canvas();
    await view.rerender({ nodes: [{ ...nodes[0], selected: true, summary: 'picked' }] });
    expect(canvas()).toBe(first);
    await view.rerender({ nodes });
    const second = canvas();
    expect(second).not.toBe(first);
    await view.rerender({ lanes: [...lanes, { id: 'b', label: 'Chain b' }] });
    expect(canvas()).not.toBe(second);
  });

  it('keeps the graph border in its container and colors the zoom controls', () => {
    expect(frameSource).toContain('overflow-hidden rounded-panel border');
    expect(frameSource).toMatch(/\.svelte-flow__controls-button[^}]+color: var\(--color-muted\)/);
    expect(frameSource).toContain("fitPadding: Padding = '8%'");
  });

  it('lets a failed graph load be tried again', () => {
    expect(graphSource).toContain('Try again');
    expect(graphSource).toContain('on:click={loadCanvas}');
  });

  it('ChainNode exposes a full link label and selection control', async () => {
    const select = vi.fn();
    render(ChainNodeView, { id: 'one', data: { node: nodes[0], selectable: true, onselect: select }, selected: false, standalone: true });
    const controls = [
      screen.getByRole('link', { name: /1a-budget.md, chain a, done, attempt 1 of 3/i }),
      screen.getByRole('link', { name: 'Log' }),
      screen.getByRole('link', { name: 'Report' }),
      screen.getByRole('button', { name: /select 1a-budget.md/i })
    ];
    expect(controls[0]).toHaveAttribute('href', '#step/run/1a-budget.md');
    expect(controls[1]).toHaveAttribute('href', '#step/run/1a-budget.md');
    expect(controls[2]).toHaveAttribute('href', '#report/run/1a-budget.md');
    for (const control of controls) expect(control).toHaveClass('nodrag', 'nopan');
    await userEvent.setup().click(screen.getByRole('button', { name: /select 1a-budget.md/i }));
    expect(select).toHaveBeenCalledWith('one');
  });

  it('ChainNode makes only pickable steps buttons, dims the rest, and shows its chip', () => {
    const pick = { ...nodes[0], pickLabel: 'Run after 1a budget.md', selected: true, chip: 'Inbox' };
    const { unmount } = render(ChainNodeView, { id: 'one', data: { node: pick, selectable: true }, selected: false, standalone: true });
    expect(screen.getByRole('button', { name: 'Run after 1a budget.md' })).toHaveAttribute('aria-pressed', 'true');
    expect(screen.getByText('Inbox')).toBeVisible();
    unmount();
    const { container } = render(ChainNodeView, { id: 'two', data: { node: { ...nodes[0], selectable: false }, selectable: true }, selected: false, standalone: true });
    expect(screen.queryByRole('button', { name: /select|run after/i })).toBeNull();
    expect(screen.getByRole('button', { name: /cannot be picked: only the last step of a chain can/ })).toHaveClass('nodrag', 'nopan');
    expect(screen.getByRole('button', { name: /cannot be picked: only the last step of a chain can/ })).toBeDisabled();
    expect(container.querySelector('article')).toHaveClass('opacity-50');
  });

  it('never breaks a duration or a wait; the source gives way', () => {
    const node = { ...nodes[0], chip: 'A bucket with a long name', duration: '28 s', wait: '1 min 20 s' };
    render(ChainNodeView, { id: 'one', data: { node }, selected: false, standalone: true });

    expect(screen.getByText('28 s')).toHaveClass('whitespace-nowrap');
    expect(screen.getByTitle('Budget wait')).toHaveClass('whitespace-nowrap');
    expect(screen.getByTitle('Budget wait').parentElement?.textContent).toBe('28 s · 1 min 20 s');
    expect(screen.getByText('A bucket with a long name')).toHaveClass('min-w-0', 'truncate');
  });

  it('switches to the screen-reader List view with the keyboard', async () => {
    render(ChainGraph, { label: 'Run graph', nodes: [{ ...nodes[0], wait: '20 s' }, nodes[1]], lanes: [{ id: 'a', label: 'Chain a' }], edges: [{ id: 'edge', source: 'one', target: 'two', state: 'running' }] });
    const flow = screen.getByRole('button', { name: 'Flow' });
    flow.focus();
    await fireEvent.keyDown(flow, { key: 'ArrowRight' });
    const list = screen.getByRole('button', { name: 'List' });
    expect(list).toHaveFocus();
    expect(list).toHaveAttribute('aria-pressed', 'true');
    expect(screen.getByRole('list', { name: 'Run graph as a list' })).toBeVisible();
    const first = within(screen.getByRole('list', { name: 'Chain a steps, in order' })).getAllByRole('listitem')[0];
    expect(first.querySelector('.font-mono.text-\\[11\\.5px\\]')?.textContent).toBe('1/3 · 6m 48s · waited 20 s');
  });

  it('keeps a focused node visible across fresh status data', async () => {
    const observed = new Map<Element, { callback: ResizeObserverCallback; observer: ResizeObserver }>();
    vi.stubGlobal('ResizeObserver', class {
      constructor(private callback: ResizeObserverCallback) {}
      observe(target: Element) { observed.set(target, { callback: this.callback, observer: this as unknown as ResizeObserver }); }
      unobserve() {}
      disconnect() {}
    });
    vi.stubGlobal('DOMMatrixReadOnly', class { m22 = 1; });

    const view = render(FlowCanvas, {
      label: 'Live run', nodes, lanes: [{ id: 'a', label: 'Chain a' }],
      edges: [{ id: 'edge', source: 'one', target: 'two', state: 'running' }]
    });
    let nodeElements: Element[] = [];
    await waitFor(() => {
      nodeElements = [...document.querySelectorAll('.svelte-flow__node')];
      expect(nodeElements).toHaveLength(2);
      expect(nodeElements.every((element) => observed.has(element))).toBe(true);
    });
    for (const element of nodeElements) {
      Object.defineProperties(element, {
        offsetWidth: { configurable: true, value: CHAIN_NODE_SIZE.width },
        offsetHeight: { configurable: true, value: CHAIN_NODE_SIZE.height }
      });
    }
    const measurement = observed.get(nodeElements[0])!;
    measurement.callback(nodeElements.map((target) => ({ target } as ResizeObserverEntry)), measurement.observer);
    await waitFor(() => expect(document.querySelector('.svelte-flow__edge path')).toBeInTheDocument());
    const viewport = document.querySelector<HTMLElement>('.svelte-flow__viewport')!;
    await waitFor(() => expect(viewport.style.transform).not.toBe('translate(0px) scale(1)'));

    const link = document.querySelector<HTMLAnchorElement>('a[href="#step/run/1a-budget.md"]')!;
    const wrapper = link.closest<HTMLElement>('.svelte-flow__node');
    await waitFor(() => expect(wrapper).toHaveStyle({ visibility: 'visible' }));
    link.focus();

    await view.rerender({
      label: 'Live run', nodes: nodes.map((node) => ({ ...node, summary: 'fresh status' })),
      lanes: [{ id: 'a', label: 'Chain a' }],
      edges: [{ id: 'edge', source: 'one', target: 'two', state: 'running' }]
    });

    expect(document.querySelector<HTMLAnchorElement>('a[href="#step/run/1a-budget.md"]')).toBe(link);
    expect(wrapper).toHaveStyle({ visibility: 'visible' });
    expect(link).toHaveFocus();
  });

  it('names every dependency of a joined step in the list representation', () => {
    const joined = [
      { ...nodes[0], id: 'parent-one', label: 'Parent one' },
      { ...nodes[0], id: 'parent-two', order: 1, label: 'Parent two' },
      { ...nodes[1], id: 'join', order: 2, label: 'Join results' }
    ];
    render(ChainGraph, {
      label: 'Joined run',
      nodes: joined,
      lanes: [{ id: 'a', label: 'Chain a' }],
      edges: [
        { id: 'one-join', source: 'parent-one', target: 'join' },
        { id: 'two-join', source: 'parent-two', target: 'join' }
      ],
      initialView: 'list'
    });
    const join = screen.getByRole('listitem', { name: /join results.*after parent one and parent two/i });
    expect(within(join).getByText('After Parent one and Parent two')).toBeVisible();
  });

  it('announces an empty graph and renders the lazy canvas when populated', async () => {
    const view = render(ChainGraph, { label: 'Empty run', nodes: [], lanes: [], edges: [] });
    expect(screen.getByRole('status')).toHaveTextContent('No steps in this run');
    await view.rerender({ label: 'Run graph', nodes, lanes: [{ id: 'a', label: 'Chain a' }], edges: [] });
    await waitFor(() => expect(screen.getByLabelText('Run graph flow canvas')).toBeInTheDocument());
    const vertical = screen.getByRole('list', { name: 'Run graph as a vertical flow' });
    expect(within(vertical).getByRole('list', { name: 'Chain a steps, in order' }).children).toHaveLength(2);
  });
});
