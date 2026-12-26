import { plural } from '../../lib/format';
import type { NoticeInput } from '../../lib/notices';
import { sourceLabel, storedSource } from '../../lib/queue';
import type { Source } from '../../lib/sources';

export type Draft = { name: string; source: string };

export const nothingRuns = (them = 'it') => `Nothing runs ${them} until you choose when.`;

export const promptsLabel = (names: string[]) => names.length === 1 ? names[0] : plural(names.length, 'prompt');

// The drafts of each source get a notice of their own, because a notice has one link.
export function draftNotices(drafts: Draft[], sources: Source[]): NoticeInput[] {
  return [...new Set(drafts.map((draft) => storedSource(draft.source)))].map((id) => {
    const names = drafts.filter((draft) => storedSource(draft.source) === id).map((draft) => draft.name);
    const [are, them] = names.length === 1 ? ['is a draft', 'it'] : ['are drafts', 'them'];
    return {
      tone: 'success',
      text: `${promptsLabel(names)} ${are}. ${nothingRuns(them)}`,
      key: `draft:${id}`,
      link: {
        href: `#prompts/waiting${id && `/${encodeURIComponent(id)}`}`,
        label: `Open ${sources.length || id ? sourceLabel(id, sources) : 'Waiting'}`
      }
    };
  });
}
