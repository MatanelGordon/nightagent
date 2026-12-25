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
const canvasSource = readFileSync(resolve(process.cwd(), 'src/lib/flow/FlowCanvas.svelte'), 'utf8');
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

  it('lets a wide canvas fill its container and adds 100 pixels of height', () => {
    vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} });
    const regular = render(FlowCanvas, {
      label: 'Regular run', nodes, lanes: [{ id: 'a', label: 'Chain a' }], edges: []
    });
    const regularCanvas = regular.container.querySelector<HTMLElement>('[data-flow-canvas]')!;
    const regularHeight = Number.parseFloat(regularCanvas.style.height);
    expect(regularCanvas.style.width).not.toBe('100%');
    regular.unmount();

    const wide = render(FlowCanvas, {
      label: 'Tonight', nodes, lanes: [{ id: 'a', label: 'Chain a' }], edges: [], wide: true
    });
    const wideCanvas = wide.container.querySelector<HTMLElement>('[data-flow-canvas]')!;
    expect(wideCanvas).toHaveStyle({ width: '100%', height: `${regularHeight + 100}px` });
  });

  it('keeps the graph border in its container and colors the zoom controls', () => {
    expect(canvasSource).toContain("wide ? 'w-full' : 'min-w-[616px] max-w-full'");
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
