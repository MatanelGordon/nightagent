import { fireEvent, render, waitFor } from '@testing-library/svelte';
import { afterEach, describe, expect, it, vi } from 'vitest';
import FlowFrame from './FlowFrame.svelte';

type Watcher = { report: ResizeObserverCallback; watched: Set<Element> };
const node = { id: 'one', position: { x: 0, y: 0 }, width: 200, height: 100, measured: { width: 200, height: 100 }, data: {} };

afterEach(() => vi.unstubAllGlobals());

describe('FlowFrame', () => {
  it('centres the graph again when the canvas changes its size, until somebody moves or zooms it', async () => {
    const watchers: Watcher[] = [];
    vi.stubGlobal('ResizeObserver', class {
      watched = new Set<Element>();
      constructor(public report: ResizeObserverCallback) { watchers.push(this); }
      observe(element: Element) { this.watched.add(element); }
      unobserve(element: Element) { this.watched.delete(element); }
      disconnect() { this.watched.clear(); }
    });
    const view = render(FlowFrame, { label: 'Run', nodes: [node], fitPadding: 0 });
    const flow = view.container.querySelector<HTMLElement>('.svelte-flow')!;
    const shown = () => view.container.querySelector<HTMLElement>('.svelte-flow__viewport')!.style.transform;
    const resize = (width: number) => {
      Object.defineProperties(flow, { clientWidth: { configurable: true, value: width }, clientHeight: { configurable: true, value: 300 } });
      watchers.filter(({ watched }) => watched.has(flow))
        .forEach((watcher) => watcher.report([{ target: flow } as unknown as ResizeObserverEntry], watcher as unknown as ResizeObserver));
    };

    resize(1000);
    await waitFor(() => expect(shown()).toBe('translate(400px, 100px) scale(1)'));
    resize(600);
    await waitFor(() => expect(shown()).toBe('translate(200px, 100px) scale(1)'));

    await fireEvent.click(view.getByRole('button', { name: /zoom in/i }));
    await waitFor(() => expect(shown()).not.toBe('translate(200px, 100px) scale(1)'));
    const zoomed = shown();
    resize(1000);
    await new Promise((resolve) => setTimeout(resolve, 50));
    expect(shown()).toBe(zoomed);
  });
});
