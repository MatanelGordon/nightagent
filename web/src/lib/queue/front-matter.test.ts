import { describe, expect, it } from 'vitest';
import { readKey, writeKey } from './front-matter';

const front = (...lines: string[]) => ['---', ...lines, '---', 'Work', ''].join('\n');
const set = (value: string) => ({ state: 'set', value });
const missing = { state: 'missing' };
const unclear = { state: 'unclear' };

describe('a key of the front matter', () => {
  it.each([
    ['a text without front matter', 'Work\n\nproject: shop', missing],
    ['an empty text', '', missing],
    ['front matter without the key', front('model: opus'), missing],
    ['a plain value', front('project: shop'), set('shop')],
    ['Windows line ends', '---\r\nproject: shop\r\n---\r\nWork', set('shop')],
    ['a comment behind it', front('project: shop # the site'), set('shop')],
    ['spaces behind it', front('project: shop \t'), set('shop')],
    ['double quotes', front('project: "shop"'), set('shop')],
    ['single quotes', front("'project': 'shop'"), set('shop')],
    ['no value', front('project:'), set('')],
    ['only a comment', front('project: # none yet'), set('')],
    ['null', front('project: null'), set('')],
    ['a tilde', front('project: ~ # none'), set('')],
    ['the word null in quotes', front('project: "null"'), set('null')],
    ['a # inside a word', front('project: a#b'), set('a#b')],
    ['the key in a comment', front('model: opus', '# project: shop'), missing],
    ['the key inside another value', front('model: |', '  project: shop'), missing],
    ['a key that only begins the same', front('projects: shop'), missing],
    ['the key twice', front('project: a', 'project: b'), unclear],
    ['an anchor', front('project: &id shop'), unclear],
    ['a tag', front('project: !!str shop'), unclear],
    ['a list on the line', front('project: [a]'), unclear],
    ['a list below', front('project:', '- a'), unclear],
    ['a value below', front('project:', '  shop'), unclear],
    ['a block', front('project: |', '  shop'), unclear],
    ['all keys in braces', front('{project: shop}'), unclear],
    ['no closing line', '---\nproject: shop\nWork', unclear],
    ['a byte order mark', '\ufeff---\nproject: shop\n---\nWork', unclear],
    ['an empty line in front', '\n---\nproject: shop\n---\nWork', unclear],
    ['a space behind the first line', '--- \nproject: shop\n---\nWork', unclear],
    ['a key behind a ?', front('? project', ': shop'), unclear],
    ['keys that are all indented', front('  model: opus', '  project: shop'), unclear],
    ['a second document', front('model: opus', '...', 'project: shop'), unclear],
    ['a first line of more than three dashes', '----\nproject: shop\n---\nWork', missing],
    ['a first line with words behind the dashes', '--- title\nproject: shop\n---\nWork', missing],
    ['a key inside quotes of an earlier line', front('model: "a', 'project: shop', 'b"'), unclear],
    ['a key inside brackets of an earlier line', front('extra_args: [a,', 'project: shop', ']'), unclear],
    ['brackets that nothing closes', front('extra_args: [a,'), unclear],
    ['a key behind brackets that were closed', front('extra_args: [', "  'it''s ]', # [", ']', 'project: shop'), set('shop')],
    ['a key behind quotes inside a block', front('model: |', '  "a [', 'project: shop'), set('shop')],
    ['a key behind a word with a quote in it', front("model: it's", 'project: shop'), set('shop')],
    ['a lone carriage return', front('model: a\rproject: shop'), unclear],
    ['a next line sign', front('model: a\u0085project: shop'), unclear],
    ['a line separator', front('model: a\u2028project: shop'), unclear],
    ['a paragraph separator', front('model: a\u2029project: shop'), unclear]
  ])('reads %s', (_name, text, value) => expect(readKey(text, 'project')).toEqual(value));

  it.each([
    ['a path', '/srv/reports/disk', '/srv/reports/disk'],
    ['a path with spaces', '/srv/my reports', '/srv/my reports'],
    ['a path in quotes', '"/srv/a # b"', '/srv/a # b'],
    ['a quote in single quotes', "'/srv/it''s'", "/srv/it's"]
  ])('reads %s of output_dir', (_name, raw, value) => expect(readKey(front(`output_dir: ${raw}`), 'output_dir')).toEqual(set(value)));

  const rich = ['# who: the night team', 'model:   opus   # the big one', '', "project:  'shop'   # the site", 'extra_args: [', '  --fast, # quick', ']'];

  it('changes only the value, also between comments and odd spaces', () => {
    const changed = rich.map((line) => line.replace("'shop'", 'api'));
    expect(writeKey(front(...rich), 'project', 'api')).toBe(front(...changed));
  });

  it('keeps Windows line ends and a text without a last line end', () => {
    expect(writeKey('---\r\nmodel: opus\r\n---\r\nWork\r\nmore', 'project', 'shop')).toBe('---\r\nmodel: opus\r\nproject: shop\r\n---\r\nWork\r\nmore');
    expect(writeKey('Work\r\nmore', 'project', 'shop')).toBe('---\r\nproject: shop\r\n---\r\nWork\r\nmore');
  });

  it('adds the key behind the others, and front matter where there is none', () => {
    expect(writeKey(front('model: opus', '# the end'), 'project', 'shop')).toBe(front('model: opus', '# the end', 'project: shop'));
    expect(writeKey('Work', 'project', 'shop')).toBe('---\nproject: shop\n---\nWork');
    expect(writeKey('', 'output_dir', '')).toBe('---\noutput_dir:\n---\n');
  });

  it('takes the key out, and the front matter with its last key', () => {
    expect(writeKey(front('model: opus', 'project: shop'), 'project', null)).toBe(front('model: opus'));
    expect(writeKey(writeKey('Work\n', 'project', 'shop'), 'project', null)).toBe('Work\n');
  });

  it('keeps what a person wrote beside the key that goes', () => {
    expect(writeKey(front('model: opus', 'project: shop # the site'), 'project', null)).toBe(front('model: opus', 'project: # the site'));
    // NightAgent cannot read front matter that has only a comment.
    expect(writeKey(front('# mine', 'project: shop'), 'project', null)).toBe(front('# mine', 'project:'));
    // Without it the rule would begin the text, and be read as front matter.
    expect(writeKey('---\nproject: shop\n---\n---\nWork\n---\n', 'project', null)).toBe('---\nproject:\n---\n---\nWork\n---\n');
  });

  it.each([
    ['the ID null', 'project', 'null', 'project: "null"'],
    ['a path with a #', 'output_dir', '/srv/a # b', 'output_dir: "/srv/a # b"'],
    ['a path with spaces', 'output_dir', '/srv/my reports', 'output_dir: "/srv/my reports"'],
    ['a path with a quote', 'output_dir', '/srv/"x"', 'output_dir: "/srv/\\"x\\""']
  ] as const)('writes %s so that it is read back', (_name, key, value, line) => {
    const text = writeKey(front('model: opus'), key, value);
    expect(text).toBe(front('model: opus', line));
    expect(readKey(text, key)).toEqual(set(value));
  });

  it('never changes a text that is unclear, or one that says it already', () => {
    for (const text of [front('project: &id shop'), '---\nproject: shop\nWork', '\ufeff---\nproject: shop\n---\nWork'])
      for (const value of ['api', '', null]) expect(writeKey(text, 'project', value)).toBe(text);
    const same = front('project:   "shop" # x');
    expect(writeKey(same, 'project', 'shop')).toBe(same);
    expect(writeKey('Work', 'project', null)).toBe('Work');
  });
});
