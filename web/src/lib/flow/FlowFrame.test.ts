import { fireEvent, render, waitFor } from '@testing-library/svelte';
import { afterEach, describe, expect, it, vi } from 'vitest';
import FlowFrame from './FlowFrame.svelte';
import source from './FlowFrame.svelte?raw';

type Watcher = { report: ResizeObserverCallback; watched: Set<Element> };
const node = { id: 'one', position: { x: 0, y: 0 }, width: 200, height: 100, measured: { width: 200, height: 100 }, data: {} };

afterEach(() => { vi.restoreAllMocks(); vi.unstubAllGlobals(); });

describe('FlowFrame', () => {
  it('lets an ordinary wheel scroll the page and keeps modifier zoom', () => {
    expect(source).toContain('zoomOnScroll={false}');
    expect(source).toContain('preventScrolling={false}');
    expect(source).toContain("zoomActivationKey={['Control', 'Meta']}");
  });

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

  it('fits on the steps in focus, and follows them only while nobody moved or zoomed it', async () => {
    const watchers: Watcher[] = [];
    vi.stubGlobal('ResizeObserver', class {
      watched = new Set<Element>();
      constructor(public report: ResizeObserverCallback) { watchers.push(this); }
      observe(element: Element) { this.watched.add(element); }
      unobserve(element: Element) { this.watched.delete(element); }
      disconnect() { this.watched.clear(); }
    });
    // As in a browser, the canvas has its size from the start.
    vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockReturnValue(1000);
    vi.spyOn(HTMLElement.prototype, 'clientHeight', 'get').mockReturnValue(300);
    const far = { ...node, id: 'two', position: { x: 1000, y: 0 } };
    const view = render(FlowFrame, { label: 'Chain', nodes: [node, far], fitPadding: 0, focus: ['two'] });
    const flow = view.container.querySelector<HTMLElement>('.svelte-flow')!;
    const shown = () => view.container.querySelector<HTMLElement>('.svelte-flow__viewport')!.style.transform;
    watchers.filter(({ watched }) => watched.has(flow))
      .forEach((watcher) => watcher.report([{ target: flow } as unknown as ResizeObserverEntry], watcher as unknown as ResizeObserver));

    await waitFor(() => expect(shown()).toBe('translate(-600px, 100px) scale(1)'));
    // The graph library finishes a fit a moment after it shows it, and a poll comes seconds later.
    await new Promise((resolve) => setTimeout(resolve, 50));
    // What a poll brings: the same steps in a new list.
    await view.rerender({ focus: ['two'] });
    await view.rerender({ focus: ['one'] });
    await waitFor(() => expect(shown()).toBe('translate(400px, 100px) scale(1)'));

    await fireEvent.click(view.getByRole('button', { name: /zoom in/i }));
    await waitFor(() => expect(shown()).not.toBe('translate(400px, 100px) scale(1)'));
    const zoomed = shown();
    await view.rerender({ focus: ['two'] });
    await new Promise((resolve) => setTimeout(resolve, 50));
    expect(shown()).toBe(zoomed);
  });
});
