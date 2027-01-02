import { expect, it, vi } from 'vitest';

// In a file of its own: the guard listens when it is loaded, which happens once.
it('guards unsaved text from the start, before any page is fetched and before the router listens', async () => {
  const listen = vi.spyOn(window, 'addEventListener');
  await import('../App.svelte');
  expect(listen.mock.calls.filter(([type]) => type === 'hashchange')).toEqual([['hashchange', expect.any(Function), { capture: true }]]);
});
