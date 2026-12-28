import { describe, expect, it } from 'vitest';
import { listText, parseList } from './list-field';
import { fieldKeys, formFor, helpFor, isAdvanced, unitFor } from './metadata';

describe('list settings', () => {
  it('turns a list to lines and back without losing an entry', () => {
    const patterns = ['(?i)usage limit|quota', '\\b429\\b', 'a, b "c"'];
    expect(parseList(listText(patterns), false)).toEqual(patterns);
    expect(parseList(listText([2, 75, -1]), true)).toEqual([2, 75, -1]);
    expect(parseList('\n 3 \n\n', true)).toEqual([3]);
    expect(listText(undefined)).toBe('');
    expect(parseList(' --flag \n\n  \nlast', false)).toEqual([' --flag ', '  ', 'last']);
  });

  it('names the line that is not a number', () => {
    expect(() => parseList('2\nfour', true)).toThrow('line 2 is not a whole number: four');
  });
});

describe('the table of settings', () => {
  it('has help for every field and no list of lines or regular expression in Basic', () => {
    expect(fieldKeys.length).toBeGreaterThan(60);
    for (const key of fieldKeys) {
      expect(helpFor(key), key).toBeTruthy();
      if (!isAdvanced(key)) expect(formFor(key), key).toBeUndefined();
    }
    expect(['harness.resume_command', 'harness.resume_args', 'harness.dir_args', 'budget.exit_codes'].map(formFor)).toEqual(['lines', 'lines', 'lines', 'numbers']);
    expect(unitFor('history.keep_days')).toBe('days');
    for (const key of ['harness.resume_command', 'folders.inbox', 'folders.scheduled', 'folders.results', 'logs.chat_context', 'logs.chat_template', 'assistant.prompt']) expect(helpFor(key), key).not.toMatch(/that wait|that repeats|step logs|the chat|Settings assistant/);
    for (const key of ['budget.patterns', 'budget.exit_codes', 'budget.lost_session_pattern', 'chains.pattern']) expect(isAdvanced(key), key).toBe(true);
  });
});
