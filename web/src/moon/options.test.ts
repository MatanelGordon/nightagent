import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { get } from 'svelte/store';

const defaults = { look: 2, still: null, nudge: true, plain: false, depth: 'simple', carve: 'normal', light: 'normal', speed: 'normal', colour: {} };

// The module reads the storage once, so each test loads a fresh copy.
const load = async () => { vi.resetModules(); return import('./options'); };

beforeEach(() => localStorage.clear());
afterEach(() => vi.restoreAllMocks());

describe('the options of Moon mode', () => {
  it('names the three looks and starts with Blue night', async () => {
    const { lookNames, moonOptions } = await load();
    expect(lookNames).toEqual({ 1: 'Realistic', 2: 'Blue night', 3: 'Low poly' });
    expect(get(moonOptions)).toEqual(defaults);
  });

  it('touches no storage until the store is read', async () => {
    const read = vi.spyOn(Storage.prototype, 'getItem');
    await load();
    expect(read).not.toHaveBeenCalled();
  });

  it('saves a change under nightagent.moon and reads it back in a new page', async () => {
    const first = await load();
    first.saveOptions({ look: 3, plain: true, still: false, colour: { 3: 'full' } });
    expect(JSON.parse(localStorage.getItem('nightagent.moon')!)).toEqual({ ...defaults, look: 3, plain: true, still: false, colour: { 3: 'full' } });
    const second = await load();
    expect(get(second.moonOptions)).toEqual({ ...defaults, look: 3, plain: true, still: false, colour: { 3: 'full' } });
  });

  it('tells its subscribers, and a later patch keeps the earlier one', async () => {
    const { moonOptions, saveOptions } = await load();
    const seen: number[] = [];
    const stop = moonOptions.subscribe((value) => seen.push(value.look));
    saveOptions({ look: 1 });
    saveOptions({ speed: 'fast' });
    stop();
    expect(seen).toEqual([2, 1, 1]);
    expect(get(moonOptions)).toMatchObject({ look: 1, speed: 'fast' });
  });

  it('falls back to the defaults for broken JSON and for a value that is no object', async () => {
    for (const text of ['{nope', 'null', '7', '"x"', '[1,2]', '']) {
      localStorage.setItem('nightagent.moon', text);
      expect(get((await load()).moonOptions), text).toEqual(defaults);
    }
  });

  it('drops unknown or malformed values field by field and keeps the good ones', async () => {
    localStorage.setItem('nightagent.moon', JSON.stringify({
      look: 7, still: 'yes', nudge: false, plain: 1, depth: 'advanced', carve: 'huge', light: 'front', speed: 'warp',
      colour: { 1: 'soft', 2: 'loud', 3: 'off', 9: 'full' }, extra: true
    }));
    expect(get((await load()).moonOptions)).toEqual({ ...defaults, nudge: false, depth: 'advanced', light: 'front', colour: { 1: 'soft', 3: 'off' } });
  });

  it('falls back to the defaults when the storage is refused, without throwing', async () => {
    vi.spyOn(Storage.prototype, 'getItem').mockImplementation(() => { throw new DOMException('denied', 'SecurityError'); });
    vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => { throw new DOMException('full', 'QuotaExceededError'); });
    const { moonOptions, saveOptions } = await load();
    expect(get(moonOptions)).toEqual(defaults);
    expect(() => saveOptions({ look: 1 })).not.toThrow();
    expect(get(moonOptions).look).toBe(1);
  });

  it('cleans a patch before it keeps it', async () => {
    const { moonOptions, saveOptions } = await load();
    saveOptions({ look: 9 as never });
    expect(get(moonOptions).look).toBe(2);
  });
});
