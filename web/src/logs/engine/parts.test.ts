import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { beforeAll, describe, expect, it, vi } from 'vitest';
import { onRequestFailed } from '../../lib/api';
import {
  chosen, coversRange, isoOf, joined, partialAfter, rangeFrom, rangeQuery,
  rawPart, readBlocks, sourceOf, sqlOf, timeOf, viewOf
} from './parts';

type LegacyParts = Record<string, (...args: never[]) => unknown>;
let legacy: LegacyParts;

beforeAll(() => {
  const source = readFileSync(resolve(process.cwd(), 'logs-db-parts.js'), 'utf8');
  Function(source)();
  legacy = (window as unknown as Window & { logsDBParts: LegacyParts }).logsDBParts;
});

describe('database parts', () => {
  it('matches legacy time, source, range, and filter helpers', () => {
    const range = { from: '2026-12-18T01:02:03Z', to: 1797552000123, app: true, ui: true, steps: ['run/a.md'], allSteps: false };
    const sources = { app: true, ui: true, steps: ['run/a.md', 'run/a.md'], allSteps: false };
    const filter = { levels: ['error', "w'arn"], events: ['step.failed'], run: 'r', step: 'a.md', text: 'Needle', from: 10.2, to: 20.2 };
    for (const value of [null, '', 0, 1797552000123, '2026-12-18T01:02:03Z']) {
      expect(timeOf(value)).toBe(legacy.timeOf(value as never));
    }
    for (const value of [0, 1797552000123, '2026-12-18T01:02:03Z']) {
      expect(isoOf(value as never)).toBe(legacy.isoOf(value as never));
    }
    for (const ref of ['a:file:10', 's:run/a.md:10:0', 's:run/folder/a.md:10:0']) {
      expect(sourceOf(ref)).toBe(legacy.sourceOf(ref as never));
    }
    expect(chosen(sources)).toEqual(legacy.chosen(sources as never));
    expect(coversRange(chosen(sources), range)).toBe(legacy.coversRange(chosen(sources) as never, range as never));
    expect(rangeQuery(range, chosen(sources), ['a:x:1'], { rows: 7, bytes: 9 })).toBe(
      legacy.rangeQuery(range as never, chosen(sources) as never, ['a:x:1'] as never, { rows: 7, bytes: 9 } as never)
    );
    expect(rangeFrom(range, range.from)).toEqual(legacy.rangeFrom(range as never, range.from as never));
    expect(viewOf(filter)).toEqual(legacy.viewOf(filter as never));
    expect(sqlOf(filter)).toBe(legacy.sqlOf(filter as never));
  });

  it('keeps app and UI as separate choices on one app cursor', () => {
    const range = { from: 0, to: 3000, app: false, ui: true, steps: [], allSteps: false };
    const sources = chosen(range);
    expect(sources).toEqual({ app: false, ui: true, steps: [], allSteps: false });
    expect(coversRange(sources, range)).toBe(true);
    expect(coversRange(chosen({ app: true }), range)).toBe(false);
    expect(rangeQuery(range, chosen({ app: true }), [], null)).not.toContain('ui=');
    expect(rangeQuery(range, sources, ['a:file:10'], null)).toContain('ui=1');
    expect(rangeQuery(range, sources, ['a:file:10'], null)).not.toContain('app=1');
    expect(new URLSearchParams(rangeQuery(range, sources, ['a:file:10'], null)).getAll('after')).toEqual(['a:file:10']);
  });

  it('adds D13 session filtering without changing SQL quoting', () => {
    expect(sqlOf({ session: "s'1\0tail" })).toContain("session = 's''1' || char(0) || 'tail'");
    expect(sqlOf({ sql: "select id from logs; -- kept\n", session: 'sess-a' })).toBe(
      "select * from logs\nwhere session = 'sess-a'\n  and id in (select id from (\nselect id from logs\n))\norder by ts, id"
    );
  });

  it('adds the source filter with SQL quoting', () => {
    expect(sqlOf({ levels: ['warn'], step: 'a.md', source: "te'am" })).toBe(
      "select * from logs\nwhere level in ('warn')\n  and step = 'a.md'\n  and source = 'te''am'\norder by ts, id"
    );
  });

  it('cuts streamed bytes only at complete line boundaries', async () => {
    const first = new Uint8Array(1024 * 1024).fill(120);
    first[first.length - 1] = 10;
    const tail = new TextEncoder().encode('{"two":2}\ncut');
    const stream = new ReadableStream<Uint8Array>({
      start(controller) { controller.enqueue(first); controller.enqueue(tail); controller.close(); }
    });
    const blobs: Blob[] = [];
    await readBlocks(stream.getReader(), blob => blobs.push(blob), {
      going: () => true, replaced: () => new Error('replaced'), signal: new AbortController().signal
    });
    expect(blobs).toHaveLength(2);
    expect(await blobs[0].text()).toHaveLength(first.length);
    expect(await blobs[1].text()).toBe('{"two":2}\n');
  });

  it('preserves joined and partial range state rules', () => {
    const state = { complete: false, moreFrom: '2026-12-18T03:00:00Z', reason: 'cut', message: 'old' };
    const result = { complete: false, moreFrom: '2026-12-18T02:00:00Z', reason: 'limit', message: 'new' };
    expect(joined(state, result)).toEqual(legacy.joined(state as never, result as never));
    expect(partialAfter(['r/old.md', 'r/a.md'], ['r/a.md', 'r/b.md'], 'part', 'cut', false)).toEqual(['r/old.md', 'r/a.md', 'r/b.md']);
    expect(partialAfter(['r/a.md'], ['r/a.md'], 'whole', null, true)).toEqual([]);
  });

  it('validates raw responses and keeps useful status details', async () => {
    const fetcher = vi.fn(async () => new Response('<html>sign in</html>', { status: 200 }));
    await expect(rawPart({ ref: 's:r/a:0:0', view: 'text', offset: 0, length: 20 }, undefined, { fetcher,
      baseURI: 'https://example.com/night/' })).rejects.toMatchObject({ status: 200, short: "not NightAgent's answer" });
    expect(String((fetcher.mock.calls as unknown[][])[0][0])).toMatch(/^https:\/\/example\.com\/night\/api\/logs\/raw\?/);
  });

  it('reports a failed raw-part request once without its ref', async () => {
    const failed = vi.fn();
    const unsubscribe = onRequestFailed(failed);
    const fetcher = vi.fn(async () => Response.json({ error: 'The row text is unavailable.' }, { status: 503 }));
    await expect(rawPart({ ref: 's:private/ref:0:0', view: 'text', offset: 0, length: 20 }, undefined, { fetcher,
      baseURI: 'https://example.com/night/' })).rejects.toThrow('The row text is unavailable.');
    expect(failed).toHaveBeenCalledOnce();
    expect(failed).toHaveBeenCalledWith({
      method: 'GET', path: '/night/api/logs/raw', status: 503, message: 'The row text is unavailable.'
    });
    unsubscribe();
  });
});
