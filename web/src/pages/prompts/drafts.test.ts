import { describe, expect, it } from 'vitest';
import { draftNotices, promptsLabel } from './drafts';
import { lab, share } from './add/test-fixtures';

describe('draft notices', () => {
  it('names one prompt and counts several', () => {
    expect(promptsLabel(['plan.md'])).toBe('plan.md');
    expect(promptsLabel(['one.md', 'two.md', 'three.md'])).toBe('3 prompts');
    expect(promptsLabel([])).toBe('0 prompts');
  });

  it('says that nothing runs a draft, with a link to it', () => {
    expect(draftNotices([{ name: 'plan.md', source: '' }], [])).toEqual([{
      tone: 'success', key: 'draft:', text: 'plan.md is a draft. Nothing runs it until you choose when.',
      link: { href: '#prompts/waiting', label: 'Open Waiting' }
    }]);
  });

  it('gives the drafts of each source a notice of their own', () => {
    const drafts = [{ name: 'a.md', source: 'lab' }, { name: 'b.md', source: 'default' }, { name: 'c.md', source: 'lab' }];
    expect(draftNotices(drafts, [share, lab])).toMatchObject([
      { text: '2 prompts are drafts. Nothing runs them until you choose when.', link: { href: '#prompts/waiting/lab', label: 'Open Lab share' } },
      { text: 'b.md is a draft. Nothing runs it until you choose when.', link: { href: '#prompts/waiting', label: 'Open Inbox' } }
    ]);
  });
});
