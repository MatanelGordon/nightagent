import { describe, expect, it } from 'vitest';
import { badge, changeNotes, facts, storedValue } from './folder-utils';
import { foldersView } from './folder-test-data';
import type { FolderReport } from './types';

const report = (extra: Partial<FolderReport>): FolderReport => ({ ...foldersView().folders[1], ...extra });

describe('folder texts', () => {
  it('stores a folder inside the Data folder by its name and any other by its path', () => {
    expect(storedValue('inbox', '/data/a/b', '/data')).toBe('a/b');
    expect(storedValue('inbox', '/data-2/a', '/data')).toBe('/data-2/a');
    expect(storedValue('inbox', '/mnt/a', '/')).toBe('mnt/a');
    expect(storedValue('share', '/data/a', '/data')).toBe('/data/a');
  });
  it('names the worst thing about a folder', () => {
    expect(badge(report({})).label).toBe('Ready');
    expect(badge(report({ issues: [{ level: 'warning', text: 'x' }] })).label).toBe('Check');
    expect(badge(report({ issues: [{ level: 'error', text: 'x' }] })).label).toBe('Conflict');
    expect(badge(report({ state: 'missing' }))).toEqual({ tone: 'bg-warn', label: 'Missing' });
    expect(badge(report({ state: 'missing', issues: [{ level: 'error', text: 'x' }] }))).toEqual({ tone: 'bg-bad', label: 'Missing' });
  });
  it('shows a projects folder that is not made yet as a faint dot, not as a warning', () => {
    const projects = { key: 'projects' as const, state: 'missing' as const, issues: [] };
    expect(badge(report(projects))).toEqual({ tone: 'bg-faint', label: 'Not made yet' });
    expect(badge(report({ ...projects, issues: [{ level: 'error', text: 'x' }] }))).toEqual({ tone: 'bg-bad', label: 'Missing' });
    expect(badge(report({ key: 'inbox', state: 'missing', issues: [] }))).toEqual({ tone: 'bg-warn', label: 'Missing' });
  });
  it('says the free space once for each disk', () => {
    expect(facts(report({ entries: 1 }))).toBe('1 entry');
    expect(facts(report({ entries: 1000, more_entries: true, other_disk: true, network: 'nfs4' }))).toBe('1000+ entries · 118 GB free · on another disk · network share (nfs4)');
    expect(facts(report({ state: 'missing' }))).toBe('');
  });
  it('says what stays behind', () => {
    const change = { key: 'inbox' as const, from: '/a', to: '/b', stays: 1 };
    expect(changeNotes(change)).toEqual(['1 entry stays in the old folder. NightAgent does not move it.']);
    expect(changeNotes({ ...change, stays: 0, creates: true })).toEqual(['Save creates the new folder.']);
    expect(changeNotes({ ...change, key: 'archive' })[0]).toMatch(/copies the past prompts/);
    expect(changeNotes({ ...change, key: 'archive' }, true)).toEqual(['1 entry stays in the old folder. NightAgent does not move it.']);
    expect(changeNotes({ ...change, key: 'share' })).toEqual([]);
  });
});
