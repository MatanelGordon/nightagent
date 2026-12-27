import { vi } from 'vitest';

type Fetch = { mock: { calls: Array<[input: RequestInfo | URL, init?: RequestInit]> } };

// The POST requests of the test. Without the page's own POST logs/ui: it leaves a moment after a notice, so it can
// arrive during a later check, or come from an earlier test of the file.
export const posts = (fetcher: Fetch = vi.mocked(fetch)) => fetcher.mock.calls.filter(([url, init]) => init?.method === 'POST' && !String(url).endsWith('/logs/ui'));
