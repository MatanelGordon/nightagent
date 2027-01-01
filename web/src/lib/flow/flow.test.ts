import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import ChainGraph from './ChainGraph.svelte';
import ChainNodeView from './ChainNode.svelte';
import { CHAIN_NODE_SIZE } from './dimensions';
import FlowCanvas from './FlowCanvas.svelte';
import PickButton from './PickButton.svelte';
import type { ChainNode } from './types';

const nodes: ChainNode[] = [
  { id: 'one', lane: 'a', order: 0, label: '1a-budget.md', state: 'done', attempts: 1, maxAttempts: 3, duration: '6 m 48 s', href: '#step/run/1a-budget.md', logHref: '#step/run/1a-budget.md', reportHref: '#report/run/1a-budget.md', selectable: true },
  { id: 'two', lane: 'a', order: 1, label: '2a-follow-up.md', state: 'running', summary: 'resumed after a usage limit', attempts: 1, maxAttempts: 3 }
];
const frameSource = readFileSync(resolve(process.cwd(), 'src/lib/flow/FlowFrame.svelte'), 'utf8');
const graphSource = readFileSync(resolve(process.cwd(), 'src/lib/flow/ChainGraph.svelte'), 'utf8');

afterEach(() => { vi.unstubAllGlobals(); localStorage.clear(); });

// measured stands in for the browser's layout: the canvas draws its arrows once every step has a size.
function measured() {
  const observed = new Map<Element, { callback: ResizeObserverCallback; observer: ResizeObserver }>();
  vi.stubGlobal('ResizeObserver', class {
    constructor(private callback: ResizeObserverCallback) {}
    observe(target: Element) { observed.set(target, { callback: this.callback, observer: this as unknown as ResizeObserver }); }
    unobserve() {}
    disconnect() {}
  });
  vi.stubGlobal('DOMMatrixReadOnly', class { m22 = 1; });
  return async (steps: number, arrows: number) => {
    let elements: Element[] = [];
    await waitFor(() => {
      elements = [...document.querySelectorAll('.svelte-flow__node')];
      expect(elements).toHaveLength(steps);
      expect(elements.every((element) => observed.has(element))).toBe(true);
    });
    for (const element of elements) Object.defineProperties(element, {
      offsetWidth: { configurable: true, value: CHAIN_NODE_SIZE.width }, offsetHeight: { configurable: true, value: CHAIN_NODE_SIZE.height }
    });
    const first = observed.get(elements[0])!;
    first.callback(elements.map((target) => ({ target } as ResizeObserverEntry)), first.observer);
    await waitFor(() => expect(document.querySelectorAll('.svelte-flow__edge')).toHaveLength(arrows));
  };
}

describe('chain flow components', () => {
  it('restores a usable ResizeObserver after a test removes its stub', () => {
    vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} });
    vi.unstubAllGlobals();

    expect(typeof ResizeObserver).toBe('function');
    expect(() => new ResizeObserver(() => undefined)).not.toThrow();
  });

  it('is as high as its steps need: a low band for one row, and up to a ceiling that only a tall one raises', () => {
    vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} });
    const canvasStyle = (shown: ChainNode[], tall?: boolean) => {
      const lanes = [...new Set(shown.map((node) => node.lane))].map((id) => ({ id, label: `Chain ${id}` }));
      const view = render(FlowCanvas, { label: 'Run', nodes: shown, lanes, edges: [], tall });
      const { width, height } = view.container.querySelector<HTMLElement>('[data-flow-canvas]')!.style;
      view.unmount();
      return { width, height: Number.parseFloat(height) };
    };
    const row = Array.from({ length: 12 }, (_, order) => ({ ...nodes[0], id: String(order), lane: 'a', order }));
    const rows = Array.from({ length: 8 }, (_, lane) => ({ ...nodes[0], id: String(lane), lane: String(lane), order: 0 }));
    const one = canvasStyle(row.slice(0, 1));

    // One row is the card at the zoom of the fit (0.8) and never under 160 px: a band, not a hall (at most 200 px).
    expect(one).toEqual({ width: '100%', height: Math.max(160, Math.ceil(CHAIN_NODE_SIZE.height / 0.8)) });
    expect(one.height).toBeLessThanOrEqual(200);
    expect(canvasStyle(row)).toEqual(one);
    expect(canvasStyle(row.slice(0, 1), true)).toEqual(one);
    const two = canvasStyle(rows.slice(0, 2)).height;
    expect(two).toBeGreaterThan(one.height);
    expect(two).toBeLessThan(620);
    expect(canvasStyle(rows).height).toBe(620);
    expect(canvasStyle(rows, true).height).toBe(720);
  });

  it('fits the graph again when it gets another column or chain, and keeps it for anything else', async () => {
    vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} });
    const lanes = [{ id: 'a', label: 'Chain a' }];
    const view = render(FlowCanvas, { props: { label: 'Chain', nodes: nodes.slice(0, 1), lanes, edges: [], focus: ['one'], anchor: 'run-1' } });
    const canvas = () => view.container.querySelector('[data-flow-canvas]');

    const first = canvas();
    await view.rerender({ nodes: [{ ...nodes[0], selected: true, summary: 'picked' }] });
    expect(canvas()).toBe(first);
    await view.rerender({ nodes });
    const second = canvas();
    expect(second).not.toBe(first);
    await view.rerender({ lanes: [...lanes, { id: 'b', label: 'Chain b' }] });
    const third = canvas();
    expect(third).not.toBe(second);

    // What a poll brings: the same steps in focus, in a new list. Only another anchor makes a new canvas.
    await view.rerender({ nodes: nodes.map((node) => ({ ...node })), focus: ['one'] });
    await view.rerender({ focus: ['two'] });
    expect(canvas()).toBe(third);
    await view.rerender({ anchor: 'run-2' });
    expect(canvas()).not.toBe(third);
  });

  it('has one Pick button: a real button that says in words and with a mark that it is picked', async () => {
    const pick = vi.fn();
    const step = { ...nodes[0], pickLabel: 'Run after 1a budget.md' };
    const view = render(PickButton, { node: step, onpick: pick });
    const button = screen.getByRole('button', { name: 'Run after 1a budget.md' });
    expect(button).toHaveTextContent(/^Pick$/);
    expect(button).toHaveAttribute('aria-pressed', 'false');
    expect(button).toHaveClass('border', 'bg-ink-700', 'px-3', 'h-9', 'max-tab:min-h-11', 'nodrag', 'nopan');
    expect(button.querySelector('svg')).toBeNull();
    await userEvent.setup().click(button);
    expect(pick).toHaveBeenCalledWith('one');

    await view.rerender({ node: { ...step, selected: true } });
    expect(button).toHaveTextContent(/^Picked$/);
    expect(button).toHaveAttribute('aria-pressed', 'true');
    expect(button.querySelector('svg')).toBeInTheDocument();
    expect(button).toHaveClass('border-accent');

    await view.rerender({ node: { ...step, selectable: false } });
    expect(button).toBeDisabled();
    expect(button).toHaveAccessibleName('1a-budget.md cannot be picked: only the last step of a chain can');
    expect(button).not.toHaveAttribute('aria-pressed');
    expect(button).toHaveTextContent(/^Pick$/);
  });

  it('shows the same words and mark inside a row that is the button itself', async () => {
    const view = render(PickButton, { node: { ...nodes[0], selected: true }, mark: true });
    expect(screen.queryByRole('button')).toBeNull();
    const mark = screen.getByText('Picked');
    expect(mark).toHaveAttribute('aria-hidden', 'true');
    expect(mark).toHaveClass('border-accent', 'h-9');
    expect(mark.querySelector('svg')).toBeInTheDocument();
    await view.rerender({ node: nodes[0], mark: true });
    expect(screen.getByText('Pick')).toHaveClass('border-line-strong', 'bg-ink-700');
  });

  it('uses that Pick button in the graph and in both lists', () => {
    // The one step card holds it; the graph node and both lists draw that card.
    expect(readFileSync(resolve(process.cwd(), 'src/lib/flow/StepCard.svelte'), 'utf8').match(/<PickButton /g)).toHaveLength(1);
    expect(graphSource.match(/<StepCard /g)).toHaveLength(2);
    expect(readFileSync(resolve(process.cwd(), 'src/lib/flow/ChainNode.svelte'), 'utf8').match(/<StepCard /g)).toHaveLength(1);
    expect(graphSource).not.toContain('<PickButton');
    expect(graphSource).not.toMatch(/aria-pressed=\{node\.selected/);
  });

  it('says where a step stands in words, and opens a step that has no page of its own', async () => {
    const open = vi.fn();
    const waiting: ChainNode[] = [
      { id: 'p1', lane: 'ahead', order: 0, label: '1a plan.md', state: 'queued', standing: 'Next', opens: true, chip: 'Inbox' },
      { id: 'p2', lane: 'ahead', order: 1, label: '2a tests.md', state: 'queued', standing: 'After 1a plan.md', opens: true }
    ];
    render(ChainGraph, { label: 'The queue', nodes: waiting, lanes: [{ id: 'ahead', label: 'Ahead' }], edges: [{ id: 'p1>p2', source: 'p1', target: 'p2' }], onopen: open, initialView: 'list' });
    const list = screen.getByRole('list', { name: 'The queue as a list' });
    const second = within(list).getByRole('listitem', { name: /2a tests\.md/ });
    expect(second).toHaveTextContent('After 1a plan.md');
    // The standing says what it waits for: it is not said twice.
    expect(second.textContent?.match(/After 1a plan\.md/g)).toHaveLength(1);
    expect(within(list).getByRole('listitem', { name: /^1a plan\.md/ })).toHaveTextContent('Inbox');
    await userEvent.setup().click(within(list).getByRole('button', { name: 'Details 2a tests.md' }));
    expect(open).toHaveBeenCalledWith('p2');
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

  it('ChainNode has one link to the step when the name and the output log share an address', () => {
    render(ChainNodeView, { id: 'one', data: { node: nodes[0] }, selected: false, standalone: true });
    expect(screen.getAllByRole('link').filter((link) => link.getAttribute('href') === '#step/run/1a-budget.md')).toHaveLength(1);
    expect(screen.queryByRole('link', { name: 'Output log' })).toBeNull();
  });

  it('ChainGraph remembers the choice of Flow or List per place, and nothing without a key', async () => {
    const bare = { label: 'Run graph', nodes: [nodes[0]], lanes: [{ id: 'a', label: 'Chain a' }], edges: [] };
    const picker = render(ChainGraph, bare);
    await userEvent.setup().click(screen.getByRole('button', { name: 'List' }));
    expect(localStorage.length).toBe(0);
    picker.unmount();
    const props = { ...bare, viewKey: 'run' };
    const first = render(ChainGraph, props);
    await userEvent.setup().click(screen.getByRole('button', { name: 'List' }));
    expect(localStorage.getItem('nightagent.flow.view.run')).toBe('list');
    first.unmount();
    render(ChainGraph, props);
    expect(screen.getByRole('list', { name: 'Run graph as a list' })).toBeInTheDocument();
    cleanup();
    // Another place, as the Queue, keeps its own choice.
    render(ChainGraph, { ...bare, viewKey: 'queue' });
    expect(screen.queryByRole('list', { name: 'Run graph as a list' })).toBeNull();
  });

  it('ChainNode exposes a full link label and selection control', async () => {
    const select = vi.fn();
    render(ChainNodeView, { id: 'one', data: { node: { ...nodes[0], logHref: '#logs/run/1a-budget.md' }, selectable: true, onselect: select }, selected: false, standalone: true });
    const controls = [
      screen.getByRole('link', { name: /1a-budget.md, chain a, done, attempt 1 of 3/i }),
      screen.getByRole('link', { name: 'Output log' }),
      screen.getByRole('link', { name: 'Report' }),
      screen.getByRole('button', { name: /select 1a-budget.md/i })
    ];
    expect(controls[0]).toHaveAttribute('href', '#step/run/1a-budget.md');
    // A first attempt is not worth a line; a later one is named in words.
    expect(screen.queryByText(/^Attempt/)).toBeNull();
    expect(controls[1]).toHaveAttribute('href', '#logs/run/1a-budget.md');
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
    expect(container.querySelector('article')).toHaveClass('border-dashed');
  });

  it('ChainNode says where a step stands, with what the step is about under it', () => {
    const step: ChainNode = { id: 'p1', lane: 'ahead', order: 0, label: '1a plan.md', state: 'queued', standing: 'Sun 27 Dec 00:00', summary: 'Plan the release', opens: true };
    const view = render(ChainNodeView, { id: 'p1', data: { node: step }, selected: false, standalone: true });
    expect(screen.getByText('Sun 27 Dec 00:00')).toBeVisible();
    expect(screen.getByText('Plan the release')).toBeVisible();
    // The words say more than the one word of its state, which they replace.
    expect(screen.queryByText('Ahead')).toBeNull();
    // They stand in the pill of the state, with its icon, as everywhere.
    expect(screen.getByRole('status')).toHaveTextContent('Sun 27 Dec 00:00');
    expect(screen.getByRole('status').querySelector('use')).toHaveAttribute('href', '#i-clock');
    expect(view.container.querySelector('.dot')).toBeNull();
    expect(screen.getByRole('button', { name: 'Details 1a plan.md' })).toHaveClass('nodrag', 'nopan');
    view.unmount();
    const bare = render(ChainNodeView, { id: 'p1', data: { node: { ...step, summary: undefined } }, selected: false, standalone: true });
    expect(screen.queryByText('—')).toBeNull();
    bare.unmount();
    // With a Pick button there is room for one line under the name: where the step stands.
    render(ChainNodeView, { id: 'p1', data: { node: { ...step, selectable: true }, selectable: true }, selected: false, standalone: true });
    expect(screen.getByText('Sun 27 Dec 00:00')).toBeVisible();
    expect(screen.queryByText('Plan the release')).toBeNull();
    expect(screen.getByRole('button', { name: 'Select 1a plan.md' })).toBeVisible();
  });

  it('never breaks a duration or a wait; the source gives way', () => {
    const node = { ...nodes[0], chip: 'A bucket with a long name', duration: '28 s', wait: '1 m 20 s' };
    render(ChainNodeView, { id: 'one', data: { node }, selected: false, standalone: true });

    expect(screen.getByText('28 s')).toHaveClass('whitespace-nowrap');
    expect(screen.getByTitle('Usage-limit wait')).toHaveClass('whitespace-nowrap');
    expect(screen.getByTitle('Usage-limit wait').parentElement?.textContent).toBe('28 s · usage-limit wait 1 m 20 s');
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
    // The card of the list is the card of the graph: a first attempt is not worth a line, the times are, and
    // the second time is named in words (a phone has no hover for a title).
    expect(within(first).queryByText(/^Attempt/)).toBeNull();
    expect(within(first).getByTitle('Usage-limit wait').parentElement?.textContent).toBe('6 m 48 s · usage-limit wait 20 s');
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

  it('draws the two arrows differently without colour, and says the rule on the special one', async () => {
    const observed = new Map<Element, { callback: ResizeObserverCallback; observer: ResizeObserver }>();
    vi.stubGlobal('ResizeObserver', class {
      constructor(private callback: ResizeObserverCallback) {}
      observe(target: Element) { observed.set(target, { callback: this.callback, observer: this as unknown as ResizeObserver }); }
      unobserve() {}
      disconnect() {}
    });
    vi.stubGlobal('DOMMatrixReadOnly', class { m22 = 1; });
    const held = 'Skipped: the previous step was canceled';
    const four: ChainNode[] = [
      ...nodes, { id: 'three', lane: 'a', order: 2, label: '3a-strict.md', state: 'canceled' },
      { id: 'four', lane: 'a', order: 3, label: '4a-after.md', state: 'skipped' }
    ];
    render(FlowCanvas, {
      label: 'Arrows', nodes: four, lanes: [{ id: 'a', label: 'Chain a' }],
      edges: [
        { id: 'plain', source: 'one', target: 'two' }, { id: 'strict', source: 'two', target: 'three', requires: true },
        { id: 'held', source: 'three', target: 'four', state: 'blocked', label: held, reason: held }
      ]
    });
    let nodeElements: Element[] = [];
    await waitFor(() => {
      nodeElements = [...document.querySelectorAll('.svelte-flow__node')];
      expect(nodeElements).toHaveLength(4);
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
    await waitFor(() => expect(document.querySelectorAll('.svelte-flow__edge')).toHaveLength(3));

    const strict = document.querySelector<SVGGElement>('.svelte-flow__edge.edge-requires')!;
    const plain = document.querySelector<SVGGElement>('.svelte-flow__edge.edge-queued:not(.edge-requires)')!;
    // The special arrow: its accessible name and hover text, a thick line, a closed head and a badge in words.
    expect(strict).toHaveAttribute('aria-label', 'From 2a-follow-up.md to 3a-strict.md. Runs only if the previous step succeeded');
    expect(plain).toHaveAttribute('aria-label', 'From 1a-budget.md to 2a-follow-up.md');
    expect(strict.querySelector('title')?.textContent).toBe('Runs only if the previous step succeeded');
    const line = (edge: Element) => edge.querySelector<SVGPathElement>('path.svelte-flow__edge-path')!;
    expect(line(strict).getAttribute('style')).toContain('stroke-width: 2.5');
    expect(line(plain).getAttribute('style')).not.toContain('stroke-width');
    expect(line(strict).getAttribute('marker-end')).toContain('arrowclosed');
    expect(line(plain).getAttribute('marker-end')).toMatch(/arrow(?!closed)/);
    const badge = document.querySelector<HTMLElement>('[data-requires-badge]')!;
    expect(badge.textContent).toBe('✓ must succeed');
    expect(badge).toHaveAttribute('title', 'Runs only if the previous step succeeded');
    expect(plain.querySelector('title')).toBeNull();
    // Both lines have the same colour: only the shape and the words differ.
    const colour = (edge: Element) => line(edge).getAttribute('style')!.match(/stroke: ([^;]+)/)![1];
    expect(colour(strict)).toBe(colour(plain));

    // An arrow that runs anyway and says why its step was skipped: the reason in words, and not the rule.
    const skipped = document.querySelector<SVGGElement>('.svelte-flow__edge.edge-blocked')!;
    expect(document.querySelector('[data-edge-reason]')).toHaveTextContent(held);
    expect(document.querySelector('[data-edge-reason]')).not.toHaveAttribute('title');
    expect(skipped.querySelector('title')).toBeNull();
    expect(skipped).toHaveAttribute('aria-label', 'From 3a-strict.md to 4a-after.md');
    expect(line(skipped).getAttribute('marker-end')).toMatch(/arrow(?!closed)/);
    expect(line(skipped).getAttribute('style')).toContain('stroke-dasharray');
  });

  it('gives every arrow of a split and of a join a way of its own, and the special one its badge each time', async () => {
    const show = measured();
    const plan = { ...nodes[0], id: 'plan', label: '1a plan.md' };
    const all: ChainNode[] = [plan, { ...plan, id: 'build', order: 1, label: '2a build.md' }, { ...plan, id: 'docs', lane: 'b', order: 1, label: '2b docs.md' }, { ...plan, id: 'join', order: 2, label: '3a join.md' }];
    render(FlowCanvas, {
      label: 'Diamond', nodes: all, lanes: [{ id: 'a', label: 'Chain a' }, { id: 'b', label: 'Chain b' }],
      edges: [
        { id: 'p-b', source: 'plan', target: 'build' }, { id: 'p-d', source: 'plan', target: 'docs', requires: true },
        { id: 'b-j', source: 'build', target: 'join', requires: true }, { id: 'd-j', source: 'docs', target: 'join', requires: true }
      ]
    });
    await show(4, 4);
    const arrows = [...document.querySelectorAll('.svelte-flow__edge')];
    const ways = arrows.map((arrow) => arrow.querySelector('path.svelte-flow__edge-path')!.getAttribute('d'));
    expect(new Set(ways).size).toBe(4);
    const rule = '. Runs only if the previous step succeeded';
    expect(new Set(arrows.map((arrow) => arrow.getAttribute('aria-label')))).toEqual(new Set([
      'From 1a plan.md to 2a build.md', `From 1a plan.md to 2b docs.md${rule}`, `From 2a build.md to 3a join.md${rule}`, `From 2b docs.md to 3a join.md${rule}`
    ]));
    expect(document.querySelectorAll('[data-requires-edge]')).toHaveLength(3);
    const badges = [...document.querySelectorAll<HTMLElement>('[data-requires-badge]')];
    expect(badges).toHaveLength(3);
    expect(new Set(badges.map((badge) => badge.closest<HTMLElement>('.svelte-flow__edge-label')!.style.transform)).size).toBe(3);
  });

  it('shows a legend of the two arrows beside the canvas whenever it has a line', async () => {
    const graph = { label: 'Run graph', nodes, lanes: [{ id: 'a', label: 'Chain a' }] };
    const view = render(ChainGraph, { ...graph, edges: [{ id: 'edge', source: 'one', target: 'two' }] });
    const legend = within(view.container).getByRole('list', { name: 'Arrows' });
    expect(within(legend).getAllByRole('listitem').map((item) => item.textContent)).toEqual([
      'Thin arrow: runs when the previous step ends, also after a failure',
      'Thick arrow with ✓: runs only if the previous step succeeded'
    ]);
    expect(legend).toHaveClass('flex-wrap');
    await view.rerender({ ...graph, edges: [] });
    expect(within(view.container).queryByRole('list', { name: 'Arrows' })).toBeNull();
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

  it('offers Flow and List only from the tablet width up, where the canvas is', () => {
    render(ChainGraph, { label: 'Run graph', nodes, lanes: [{ id: 'a', label: 'Chain a' }], edges: [] });
    const toggle = document.querySelector('[data-view-toggle]')!;
    expect(toggle).toHaveClass('hidden', 'tab:flex');
    expect(within(toggle as HTMLElement).getByText('Flow')).toBeInTheDocument();
  });

  it('announces an empty graph and renders the lazy canvas when populated', async () => {
    const view = render(ChainGraph, { label: 'Empty run', nodes: [], lanes: [], edges: [] });
    expect(screen.getByRole('status')).toHaveTextContent('No steps in this run');
    await view.rerender({ label: 'Run graph', nodes, lanes: [{ id: 'a', label: 'Chain a' }], edges: [] });
    await waitFor(() => expect(screen.getByLabelText('Run graph flow canvas')).toBeInTheDocument());
    const vertical = screen.getByRole('list', { name: 'Run graph as a vertical flow' });
    expect(within(vertical).getByRole('list', { name: 'Chain a steps, in order' }).children).toHaveLength(2);
  });

  it('says on a step that waits for a free lane what that means', () => {
    render(ChainNodeView, { id: 'two', data: { node: { ...nodes[1], state: 'queued', standing: 'Waiting for a free lane' } }, selected: false, standalone: true });
    expect(screen.getByText('Waiting for a free lane')).toBeVisible();
    expect(screen.getByRole('status')).toHaveAttribute('title', 'It is ready. Prompts at once (Settings, Harness) are all in use.');
    expect(screen.getByRole('status').querySelector('use')).toHaveAttribute('href', '#i-clock');
  });
});
