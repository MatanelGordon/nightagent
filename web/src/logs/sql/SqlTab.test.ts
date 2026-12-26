import { fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import type { LogsDB, LogsPageHooks, QueryResult } from '../engine';
import SqlTab from './SqlTab.svelte';

function deferred<T>() {
  let resolve!: (value: T) => void;
  let reject!: (reason?: unknown) => void;
  const promise = new Promise<T>((yes, no) => { resolve = yes; reject = no; });
  return { promise, resolve, reject };
}

function harness(query = vi.fn<() => Promise<QueryResult>>(async () => ({ columns: ['id', 'event'], rows: [[16, 'step.failed']], more: false, ms: 7 }))) {
  const db = {
    state: { rows: 446 }, query, stopQuery: vi.fn(async () => undefined),
    export: vi.fn(async () => ({ blob: new Blob(['id\n16\n']), rows: 1, complete: true }))
  } as unknown as LogsDB;
  const page = {
    register: vi.fn(), part: vi.fn(), on: vi.fn(() => () => undefined), setFilter: vi.fn(async () => ({ count: 1 })), showRow: vi.fn(),
    info: { events: [] }
  } as unknown as LogsPageHooks;
  return { db, page, query };
}

beforeEach(() => localStorage.clear());

describe('SqlTab', () => {
  it('restores the full Monaco draft after running a selection and leaving Logs', async () => {
    const { db, page, query } = harness();
    const draft = 'select id from logs;\nselect 2;';
    const editor = {
      getModel: () => ({ getValue: () => draft, getValueInRange: () => 'select id from logs' }),
      getSelection: () => ({ isEmpty: () => false }), addCommand: vi.fn(), dispose: vi.fn()
    };
    const loadMonaco = async () => ({
      editor: { create: () => editor }, KeyMod: { CtrlCmd: 1, WinCtrl: 2 }, KeyCode: { Enter: 3 }
    } as unknown as import('./contracts').Monaco);
    const first = render(SqlTab, { db, page, active: true, persist: true, loadMonaco });
    await waitFor(() => expect(screen.getByLabelText('SQL editor')).toHaveAttribute('data-editor', 'monaco'));
    await fireEvent.click(screen.getByRole('button', { name: 'Run' }));
    expect(query).toHaveBeenCalledWith('select id from logs', { owner: 'sql' });
    first.unmount();
    render(SqlTab, { db, page, active: true, persist: true, compact: true });
    expect(screen.getByRole('textbox', { name: 'SQL query' })).toHaveValue(draft);
    expect(screen.getByRole('table', { name: /Result/ })).toBeVisible();
  });

  it('runs selected SQL with Ctrl+Enter and opens linked result rows from the keyboard', async () => {
    const { db, page, query } = harness();
    render(SqlTab, { db, page, active: true, compact: true });
    const editor = screen.getByRole('textbox', { name: 'SQL query' }) as HTMLTextAreaElement;
    await userEvent.setup().clear(editor);
    await userEvent.setup().type(editor, 'select 1; select id, event from logs');
    editor.setSelectionRange(10, editor.value.length);
    await fireEvent.keyDown(editor, { key: 'Enter', ctrlKey: true });
    await waitFor(() => expect(query).toHaveBeenCalledWith('select id, event from logs', { owner: 'sql' }));
    const table = await screen.findByRole('table', { name: /Result/ });
    expect(within(table).getByRole('columnheader', { name: 'event' })).toBeVisible();
    const row = within(table).getByRole('row', { name: /16 step.failed/ });
    row.focus();
    await fireEvent.keyDown(row, { key: 'Enter' });
    expect(page.showRow).toHaveBeenCalledWith(16);
  });

  it('announces loading, empty and error states without discarding the last result', async () => {
    const pending = deferred<QueryResult>();
    const query = vi.fn()
      .mockResolvedValueOnce({ columns: ['n'], rows: [[1]], more: false, ms: 2 })
      .mockReturnValueOnce(pending.promise)
      .mockRejectedValueOnce(new Error('no such column: levl'));
    const { db, page } = harness(query);
    render(SqlTab, { db, page, active: true, compact: true });
    const editor = screen.getByRole('textbox', { name: 'SQL query' });
    await userEvent.setup().clear(editor);
    await userEvent.setup().type(editor, 'select 1');
    await userEvent.setup().click(screen.getByRole('button', { name: /^Run/ }));
    expect(await screen.findByRole('status')).toHaveTextContent('1 row');
    await userEvent.setup().click(screen.getByRole('button', { name: /^Run/ }));
    expect(screen.getByLabelText('SQL editor')).toHaveAttribute('aria-busy', 'true');
    expect(screen.getByRole('button', { name: 'Stop' })).toBeEnabled();
    pending.resolve({ columns: [], rows: [], more: false, ms: 3 });
    await waitFor(() => expect(screen.getByRole('status')).toHaveTextContent('0 rows'));
    await userEvent.setup().click(screen.getByRole('button', { name: /^Run/ }));
    expect(await screen.findByRole('alert')).toHaveTextContent('no such column: levl');
    expect(screen.getByText('The query returned no columns.')).toBeVisible();
  });

  it('keeps successful queries as recent choices and exposes the empty recent state', async () => {
    const first = harness();
    const view = render(SqlTab, { db: first.db, page: first.page, active: true, compact: true });
    await userEvent.setup().click(screen.getByRole('button', { name: 'Recent' }));
    expect(screen.getByRole('menu')).toHaveTextContent('No queries yet');
    await userEvent.setup().keyboard('{Escape}');
    await userEvent.setup().click(screen.getByRole('button', { name: /^Run/ }));
    await waitFor(() => expect(first.query).toHaveBeenCalled());
    view.unmount();
    const second = harness();
    render(SqlTab, { db: second.db, page: second.page, active: true, compact: true });
    await userEvent.setup().click(screen.getByRole('button', { name: 'Recent' }));
    expect(screen.getByRole('menu').querySelector('button')).toBeTruthy();
  });

  it('falls back to the accessible plain editor when Monaco cannot load', async () => {
    const { db, page } = harness();
    render(SqlTab, { db, page, active: true, compact: false, loadMonaco: vi.fn(async () => { throw new Error('offline'); }) });
    expect(await screen.findByText(/plain text field/i)).toBeVisible();
    expect(screen.getByRole('textbox', { name: 'SQL query' })).toBeVisible();
    expect(screen.getByLabelText('SQL editor')).toHaveAttribute('data-editor', 'plain');
  });

  it('updates the loaded-row total supplied by the page', async () => {
    const { db, page } = harness();
    const view = render(SqlTab, { db, page, active: true, compact: true, loadedRows: 446 });
    expect(screen.getByText(/over the 446 loaded rows/)).toBeInTheDocument();
    db.state.rows = 500;
    await view.rerender({ loadedRows: 500 });
    expect(screen.getByText(/over the 500 loaded rows/)).toBeInTheDocument();
    await view.rerender({ loadedRows: 1 });
    expect(screen.getByText(/over the 1 loaded row$/)).toBeInTheDocument();
  });
});
