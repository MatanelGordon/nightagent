import { describe, expect, it, vi } from 'vitest';
import { createSQLiteLanguage, markOf, stateAtEnd } from './sqlite-language';

function monaco() {
  const registrations: Record<string, unknown> = {};
  return {
    registrations,
    MarkerSeverity: { Error: 8 },
    languages: {
      CompletionItemKind: { Field: 1, EnumMember: 2, Class: 3, Function: 4, Keyword: 5 },
      CompletionItemInsertTextRule: { InsertAsSnippet: 4 },
      register: vi.fn(), setLanguageConfiguration: vi.fn(), setMonarchTokensProvider: vi.fn(),
      registerCompletionItemProvider: vi.fn((_id, provider) => { registrations.complete = provider; }),
      registerHoverProvider: vi.fn((_id, provider) => { registrations.hover = provider; })
    },
    editor: { defineTheme: vi.fn(), setModelMarkers: vi.fn() }
  };
}

const registry = [{ name: 'session.failed', level: 'error', area: 'session', meaning: 'The session failed', hint: 'Read it',
  fields: [{ name: 'exit_code', meaning: 'Process status' }] }];

function model(value: string) {
  return {
    getValue: () => value, getValueInRange: () => value, getLineContent: () => value,
    getWordUntilPosition: () => ({ word: '', startColumn: value.length + 1, endColumn: value.length + 1 }),
    getWordAtPosition: () => ({ word: 'session', startColumn: 8, endColumn: 15 }),
    getVersionId: () => 1, isDisposed: () => false, getPositionAt: (offset: number) => ({ lineNumber: 1, column: offset + 1 }),
    onDidChangeContent: () => ({ dispose: vi.fn() })
  };
}

describe('SQLite language', () => {
  it('tracks SQL lexical state and places SQLite errors on the named word', () => {
    expect(stateAtEnd("select ';--', [x] /* done */ from logs")).toEqual({ state: 'code', start: 14 });
    expect(stateAtEnd("select 'open")).toEqual({ state: 'string', start: 7 });
    expect(markOf('select levl from logs', 'no such column: levl')).toEqual({ start: 7, end: 11 });
    expect(markOf('\n\nselect 1', 'syntax error')).toEqual({ start: 2, end: 10 });
  });

  it('registers one language with D13 session documentation and registry-aware completion', () => {
    const api = monaco();
    const language = createSQLiteLanguage({ registry: () => registry, check: vi.fn(async () => null), onRows: () => () => undefined });
    const first = language.language(api as never);
    expect(language.language(api as never)).toBe(first);
    expect(api.languages.register).toHaveBeenCalledWith({ id: 'sqlite', aliases: ['SQLite'] });
    const provider = api.registrations.complete as { provideCompletionItems(model: unknown, position: unknown): { suggestions: Array<{ label: string; documentation?: unknown }> } };
    const suggestions = provider.provideCompletionItems(model('select ') as never, { lineNumber: 1, column: 8 } as never).suggestions;
    expect(suggestions.some(item => item.label === 'session')).toBe(true);
    expect(suggestions.find(item => item.label === 'session')?.documentation).toContain('agent session');
    expect(suggestions.find(item => item.label === 'source')?.documentation).toContain('source');
    expect(api.editor.defineTheme).toHaveBeenCalledWith('nightagent', expect.objectContaining({
      rules: expect.arrayContaining([expect.objectContaining({ token: 'identifier.quoted' }), expect.objectContaining({ token: 'variable' })]),
      colors: expect.objectContaining({ 'editorLineNumber.foreground': '#5A6090', 'editor.selectionBackground': '#3A416C' })
    }));
  });

  it('completes event names and JSON fields inside strings', () => {
    const api = monaco();
    const language = createSQLiteLanguage({ registry: () => registry, check: vi.fn(async () => null), onRows: () => () => undefined });
    language.language(api as never);
    const provider = api.registrations.complete as { provideCompletionItems(model: unknown, position: unknown): { suggestions: Array<{ label: string }> } };
    const eventSQL = "select * from logs where event = 'sess";
    expect(provider.provideCompletionItems(model(eventSQL) as never, { lineNumber: 1, column: eventSQL.length + 1 } as never).suggestions)
      .toEqual(expect.arrayContaining([expect.objectContaining({ label: 'session.failed' })]));
    const fieldSQL = "select data ->> 'ex";
    expect(provider.provideCompletionItems(model(fieldSQL) as never, { lineNumber: 1, column: fieldSQL.length + 1 } as never).suggestions)
      .toEqual(expect.arrayContaining([expect.objectContaining({ label: 'exit_code' })]));

    const levelSQL = "select * from logs where level = 'e";
    expect(provider.provideCompletionItems(model(levelSQL) as never, { lineNumber: 1, column: levelSQL.length + 1 } as never).suggestions)
      .toEqual(expect.arrayContaining([expect.objectContaining({ label: 'error' })]));
    const areaSQL = "select * from logs where area = 's";
    expect(provider.provideCompletionItems(model(areaSQL) as never, { lineNumber: 1, column: areaSQL.length + 1 } as never).suggestions)
      .toEqual(expect.arrayContaining([expect.objectContaining({ label: 'session' })]));
    expect(provider.provideCompletionItems(model('select "open') as never, { lineNumber: 1, column: 13 } as never).suggestions).toEqual([]);
  });

  it('explains tables, event literals, levels, and registry fields on hover', () => {
    const api = monaco();
    const language = createSQLiteLanguage({ registry: () => registry, check: vi.fn(async () => null), onRows: () => () => undefined });
    language.language(api as never);
    const provider = api.registrations.hover as { provideHover(model: unknown, position: unknown): { contents: Array<{ value: string }> } | null };
    const eventSQL = "select 'session.failed'";
    expect(provider.provideHover(model(eventSQL) as never, { lineNumber: 1, column: 12 } as never)?.contents[0].value).toContain('The session failed');
    const levelSQL = "select 'error'";
    expect(provider.provideHover(model(levelSQL) as never, { lineNumber: 1, column: 10 } as never)?.contents[0].value).toContain('needs a person');
    const fieldSQL = "select data ->> 'exit_code' from logs where event = 'session.failed'";
    expect(provider.provideHover(model(fieldSQL) as never, { lineNumber: 1, column: 20 } as never)?.contents[0].value).toContain('Process status');
    expect(provider.provideHover(model('select session from logs') as never, { lineNumber: 1, column: 10 } as never)?.contents[0].value).toContain('logs.session');
  });

  it('debounces SQLite checks, marks the reported token, and disposes listeners', async () => {
    vi.useFakeTimers();
    try {
      const api = monaco();
      const check = vi.fn(async () => ({ message: 'no such column: levl' }));
      let changed: () => void = () => undefined;
      let rows: () => void = () => undefined;
      const changedDispose = vi.fn();
      const rowsDispose = vi.fn();
      const watched = {
        ...model('select levl from logs'),
        onDidChangeContent(listener: () => void) { changed = listener; return { dispose: changedDispose }; }
      };
      const language = createSQLiteLanguage({ registry: () => registry, check, onRows(listener) { rows = listener; return rowsDispose; } });
      const installed = language.language(api as never);
      const watcher = installed.watch({ getModel: () => watched } as never);
      changed();
      rows();
      await vi.advanceTimersByTimeAsync(400);
      expect(check).toHaveBeenCalledOnce();
      expect(api.editor.setModelMarkers).toHaveBeenCalledWith(watched, 'sqlite', [expect.objectContaining({ message: 'no such column: levl',
        startColumn: 8, endColumn: 12, severity: 8 })]);
      watcher.check();
      watcher.dispose();
      await vi.runAllTimersAsync();
      expect(changedDispose).toHaveBeenCalledOnce();
      expect(rowsDispose).toHaveBeenCalledOnce();
    } finally {
      vi.useRealTimers();
    }
  });
});
