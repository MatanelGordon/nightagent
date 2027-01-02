import { describe, expect, it } from 'vitest';
import type { Project } from './api';
import { changedKeys, draftOf, merge, putBody, type Draft, type Key } from './edit-form';
import { project } from './project-test-data';

const stored: Project = { ...project('shop', 'Shop', '/srv/shop'), context: 'docs', defaults: { model: '', timeout: '1h', max_retries: null, extra_args: ['--a'] } };
const base = draftOf(stored);

describe('the merge of what was typed with what is stored now', () => {
  // What was typed, what is stored now, what the draft then has, and which keys both sides changed.
  const rows: Array<[string, Partial<Draft>, Partial<Draft>, Partial<Draft>, Key[]]> = [
    ['only they changed the context', {}, { contextKind: 'none', contextPath: '' }, { contextKind: 'none', contextPath: '' }, []],
    ['only you changed the context', { contextKind: 'none' }, { model: 'qwen' }, { contextKind: 'none', model: 'qwen' }, []],
    ['both changed the context', { contextPath: 'mine' }, { contextKind: 'none', contextPath: '' }, { contextKind: 'folder', contextPath: 'mine' }, ['context']],
    ['a folder still to be named against none', { contextPath: '' }, { contextKind: 'none', contextPath: '' }, { contextKind: 'folder', contextPath: '' }, ['context']],
    ['retries 0 against empty', { retries: '0' }, { timeout: '2h' }, { retries: '0', timeout: '2h' }, []],
    ['they set retries to 0', { name: 'Mine' }, { retries: '0' }, { name: 'Mine', retries: '0' }, []],
    ['both changed the flags', { flags: '--a\n--b' }, { flags: '--c' }, { flags: '--a\n--b' }, ['flags']],
    ['both typed the same', { decisions: 'loose' }, { decisions: 'loose' }, { decisions: 'loose' }, []],
    ['one at a time and decisions', { one: false }, { decisions: 'strict' }, { one: false, decisions: 'strict' }, []]
  ];
  it.each(rows)('%s', (_name, typed, now, expected, both) => {
    const merged = merge(base, { ...base, ...typed }, { ...base, ...now });
    expect(merged.draft).toEqual({ ...base, ...expected });
    expect(merged.both).toEqual(both);
  });

  it('can be repeated: what is stored now is the base of the next one', () => {
    const now = { ...base, name: 'Theirs', model: 'one' };
    const first = merge(base, { ...base, description: 'Mine' }, now);
    const second = merge(now, first.draft, { ...now, model: 'two' });
    expect(second.draft).toEqual({ ...now, model: 'two', description: 'Mine' });
    expect(second.theirs).toEqual(['model']);
    expect(changedKeys({ ...now, model: 'two' }, second.draft)).toEqual(['description']);
  });
});

describe('the body of PUT', () => {
  it('tells 0 retries from none, and leaves null out', () => {
    expect(putBody(stored, base, base).defaults).toEqual({ model: '', timeout: '1h', extra_args: ['--a'] });
    expect(putBody(stored, base, { ...base, retries: '0' }).defaults.max_retries).toBe(0);
  });
  it('sends what was not touched as it is stored, also with spaces at its ends', () => {
    const odd = { ...stored, description: ' text \r\n', context: ' docs ' };
    expect(putBody(odd, draftOf(odd), { ...draftOf(odd), name: ' New ' })).toMatchObject({ name: 'New', description: ' text \r\n', context: ' docs ' });
  });
});
