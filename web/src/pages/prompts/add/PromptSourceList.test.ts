import { fireEvent, render, screen, within } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import type { Source } from '../../../lib/sources';
import type { PromptSourceGroup } from './form';
import PromptSourceList from './PromptSourceList.svelte';

const source = (id: string, name: string): Source => ({
  id, kind: 'folder', name, enabled: true, priority: 50, schedule_by_name: false,
  snapshot: 'move', read_only: false, timeout: '30s', fields: { path: `/mnt/${id}`, inbox: 'prompts' },
  builtin: id === 'default', environment: {}, status: { health: 'ok', publishing: 0, copies_waiting: 0 }
});
const item = (name: string) => ({
  name, title: `Title of ${name}`, bytes: 42, modified: '2026-12-24T10:00:00Z', issue: '', queued: false
});
const group = (id: string, name: string, names: string[]): PromptSourceGroup => ({
  id, name, items: names.map(item), listed: true, loading: false, error: '', errorCode: ''
});
const sources = [source('default', 'Inbox'), source('lab', 'Lab'), source('team', 'Team')];

describe('PromptSourceList', () => {
  it('uses the selected props as the only source of the tick', async () => {
    const user = userEvent.setup();
    const groups = [group('', 'Inbox', ['inbox.md'])];
    const view = render(PromptSourceList, {
      props: { groups, sources, selectedSource: '', selectedFile: '', showHeaders: false, onpick: vi.fn() }
    });

    const option = screen.getByRole('option', { name: /inbox\.md/ });
    await user.click(option);
    expect(option).toHaveAttribute('aria-selected', 'false');
    await view.rerender({ groups, sources, selectedSource: '', selectedFile: 'inbox.md', showHeaders: false });
    expect(option).toHaveAttribute('aria-selected', 'true');
    await view.rerender({ groups, sources, selectedSource: '', selectedFile: '', showHeaders: false });
    expect(option).toHaveAttribute('aria-selected', 'false');
  });

  it('gives exactly one visible option a tab stop when the first group is empty or the pick is hidden', () => {
    render(PromptSourceList, {
      props: {
        groups: [group('lab', 'Lab', []), group('team', 'Team', ['first.md', 'second.md'])],
        sources, selectedSource: 'lab', selectedFile: 'hidden.md'
      }
    });

    const options = screen.getAllByRole('option');
    expect(options.filter((option) => option.getAttribute('tabindex') === '0')).toEqual([options[0]]);
  });

  it('keeps headings and source controls outside named listboxes while arrows cross groups', async () => {
    render(PromptSourceList, {
      props: { groups: [group('lab', 'Lab', ['lab.md']), group('team', 'Team', ['team.md'])], sources }
    });

    const lab = screen.getByRole('group', { name: 'Lab' });
    const team = screen.getByRole('group', { name: 'Team' });
    const labList = within(lab).getByRole('listbox', { name: 'Lab' });
    const teamList = within(team).getByRole('listbox', { name: 'Team' });
    expect(within(labList).queryByRole('heading', { name: 'Lab' })).not.toBeInTheDocument();
    expect(within(labList).queryByRole('button', { name: 'Refresh' })).not.toBeInTheDocument();
    expect(within(teamList).getByRole('option', { name: /team\.md/ })).toBeVisible();

    const first = within(labList).getByRole('option', { name: /lab\.md/ });
    first.focus();
    await fireEvent.keyDown(first, { key: 'ArrowDown' });
    expect(within(teamList).getByRole('option', { name: /team\.md/ })).toHaveFocus();
  });
});
