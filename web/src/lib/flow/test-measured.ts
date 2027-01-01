import { waitFor } from '@testing-library/svelte';
import { expect, vi } from 'vitest';
import { CHAIN_NODE_SIZE } from './dimensions';

// measured stands in for the browser's layout: the canvas draws its arrows once every step has a size.
export function measured() {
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
