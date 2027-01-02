import { cleanup, fireEvent, render, screen, within } from '@testing-library/svelte';
import { afterEach, describe, expect, it, vi } from 'vitest';
import ChainGraph from './ChainGraph.svelte';
import ChainNodeView from './ChainNode.svelte';
import { waitsFor } from './sentences';
import type { ChainEdge, ChainLane, ChainNode } from './types';

const first: ChainNode = {
  id: 'facts', lane: 'b', order: 0, label: '1-moon-facts.md', state: 'done', duration: '12 s',
  href: '#step/run/1-moon-facts.md', answerHref: '#step/run/1-moon-facts.md/answer',
  reportHref: '#report/run/1-moon-facts.md', logHref: '#step/run/1-moon-facts.md/log'
};
const reader: ChainNode = { ...first, id: 'reader', label: '1-moon-reader.md', href: '#step/run/1-moon-reader.md' };
const joined: ChainNode = {
  id: 'fails', lane: 'b', order: 1, label: '5-moon-fails-on-purpose.md', state: 'failed', attempts: 2, maxAttempts: 3,
  href: '#step/run/5-moon-fails-on-purpose.md', logHref: '#step/run/5-moon-fails-on-purpose.md/log'
};
const waiting: ChainNode = { id: 'last', lane: 'b', order: 2, label: '6-moon-last.md', state: 'queued', href: '#step/run/6-moon-last.md' };
const nodes = [first, reader, joined, waiting];
const edges: ChainEdge[] = [
  { id: 'a', source: 'facts', target: 'fails' }, { id: 'b', source: 'reader', target: 'fails' }, { id: 'c', source: 'fails', target: 'last' }
];
// The last step is still to run behind the failed one, so the chain did not stop: it shows its count.
const lanes: ChainLane[] = [{ id: 'b', label: 'Chain B', summary: '2 of 4 done' }];
const sentence = 'After 1-moon-facts.md and 1-moon-reader.md';

// The three renderings of one step: the Flow node, the List card and the phone card.
function renderings(node: ChainNode) {
  // The step stands in the graph as it was given, also when a test changed it.
  const drawn = nodes.map((other) => other.id === node.id ? node : other);
  const flow = render(ChainNodeView, { id: node.id, data: { node, waits: waitsFor(node, drawn, edges) }, selected: false, standalone: true });
  const list = render(ChainGraph, { label: 'Run', nodes: drawn, edges, lanes, initialView: 'list' });
  const phone = render(ChainGraph, { label: 'Run', nodes: drawn, edges, lanes, initialView: 'flow' });
  const item = (view: typeof list, name: string) => within(within(view.container).getByRole('list', { name })).getByRole('listitem', { name: new RegExp(`^${node.label}`) });
  return {
    flow: flow.container.querySelector<HTMLElement>('article')!,
    list: item(list, 'Run as a list'),
    phone: item(phone, 'Run as a vertical flow')
  };
}

const card = (inside: HTMLElement) => inside.querySelector<HTMLElement>('[data-step-card]')!;
// The Flow node is the small one: the size of the name, the link over the whole card and the cut of its lines are all that differ.
const markup = (inside: HTMLElement) => card(inside).innerHTML.replace(/<!--.*?-->/g, '').replace(/ aria-label="[^"]*"/g, '').replace(/ (text-xs|after:absolute after:inset-0) link/, ' link').replace(/ line-clamp-2 break-words/g, ' truncate').replace(/text-faint break-words/g, 'text-faint truncate').replace(/min-w-0 whitespace-normal \[overflow-wrap:anywhere\]/g, 'min-w-0 truncate');

describe('the step card', () => {
  afterEach(cleanup);

  it('has the links Answer, Report and Output log and the status in the Flow node, the List card and the phone card', () => {
    for (const [name, inside] of Object.entries(renderings(first))) {
      const scope = within(card(inside));
      expect(scope.getByRole('link', { name: 'Answer' }), name).toHaveAttribute('href', '#step/run/1-moon-facts.md/answer');
      expect(scope.getByRole('link', { name: 'Report' }), name).toHaveAttribute('href', '#report/run/1-moon-facts.md');
      expect(scope.getByRole('link', { name: 'Output log' }), name).toHaveAttribute('href', '#step/run/1-moon-facts.md/log');
      // The status is the last thing of the first row, beside the name, in each of them.
      expect(card(inside).firstElementChild!.lastElementChild, name).toBe(scope.getByRole('status'));
      expect(scope.getByRole('status'), name).toHaveTextContent('Done');
    }
  });

  it('draws the same markup in all three', () => {
    for (const step of [first, joined, waiting]) {
      const { flow, list, phone } = renderings(step);
      expect(markup(list)).toBe(markup(phone));
      expect(markup(flow)).toBe(markup(list));
      cleanup();
    }
  });

  it('invents no link: a step without an answer or a report has none, and one that has not run has no link but its name', () => {
    for (const [name, inside] of Object.entries(renderings(joined))) {
      const scope = within(card(inside));
      expect(scope.queryByRole('link', { name: 'Answer' }), name).toBeNull();
      expect(scope.queryByRole('link', { name: 'Report' }), name).toBeNull();
      expect(scope.getByRole('link', { name: 'Output log' }), name).toBeVisible();
      expect(scope.getByText('Attempt 2 (max 3)'), name).toBeVisible();
    }
    cleanup();
    for (const inside of Object.values(renderings(waiting))) expect(within(card(inside)).getAllByRole('link')).toHaveLength(1);
  });

  it('says what a step waits for in the same words in Flow and in both lists', () => {
    expect(waitsFor(joined, nodes, edges)).toBe(sentence);
    for (const [name, inside] of Object.entries(renderings(joined))) {
      expect(card(inside).querySelector('[data-step-waits]'), name).toHaveTextContent(sentence);
    }
  });

  it('shows its words whole in a list card and cut in the fixed Flow node', () => {
    const long: ChainNode = { ...joined, summary: 'A first line of the answer that is long enough to need two lines in a list card' };
    const { flow, list, phone } = renderings(long);
    for (const [name, inside] of Object.entries({ list, phone })) {
      const waits = card(inside).querySelector('[data-step-waits]')!;
      expect(waits.className, name).not.toMatch(/\btruncate\b/);
      expect(waits.className, name).toMatch(/\bbreak-words\b/);
      const line = within(card(inside)).getByText(long.summary!);
      expect(line.className, name).toMatch(/\bline-clamp-2\b/);
      expect(line.className, name).not.toMatch(/\btruncate\b/);
    }
    expect(card(flow).querySelector('[data-step-waits]')!.className).toMatch(/\btruncate\b/);
    const cut = within(card(flow)).getByText(long.summary!);
    expect(cut.className).toMatch(/\btruncate\b/);
    expect(cut.className).not.toMatch(/line-clamp/);
  });

  it('shows whole where a prompt of the Queue stands in a list card, and cut in the fixed Flow node', () => {
    const standing = 'After 1a-collect-the-facts-for-the-long-quarterly-report.md and 1b-read-what-the-last-reviewer-said.md';
    const { flow, list, phone } = renderings({ ...waiting, standing });
    for (const [name, inside] of Object.entries({ list, phone })) {
      const words = within(card(inside)).getByText(standing);
      expect(words, name).toHaveClass('whitespace-normal', '[overflow-wrap:anywhere]');
      expect(words, name).not.toHaveClass('truncate');
    }
    expect(within(card(flow)).getByText(standing)).toHaveClass('truncate');
  });

  it('says why a chain stopped above the Flow canvas and in both lists', () => {
    const flow = render(ChainGraph, { label: 'Run', nodes, edges, lanes, initialView: 'flow' });
    expect(within(flow.container).getByRole('list', { name: 'Run chains' })).toHaveTextContent('Chain B · 2 of 4 done');
    expect(within(flow.container).getByRole('list', { name: 'Run as a vertical flow' })).toHaveTextContent('2 of 4 done');
    cleanup();
    render(ChainGraph, { label: 'Run', nodes, edges, lanes, initialView: 'list' });
    expect(screen.getByRole('list', { name: 'Run as a list' })).toHaveTextContent('2 of 4 done');
  });

  it('shows the switch Last run must succeed on a prompt that waits for something, in the List and on the phone', async () => {
    const ontoggle = vi.fn();
    const prompt: ChainNode = { ...waiting, canToggle: true, requiresSuccess: false };
    for (const initialView of ['list', 'flow'] as const) {
      const view = render(ChainGraph, { label: 'Queue', nodes: [first, prompt], edges: [{ id: 'c', source: 'facts', target: 'last' }], lanes, initialView, ontoggle });
      const toggle = within(view.container).getByRole('switch', { name: 'Last run must succeed' });
      expect(toggle).toHaveAttribute('aria-checked', 'false');
      expect(within(view.container).getByText('On: skipped if the step before it fails. Off: it runs anyway.')).toBeInTheDocument();
      expect(view.container.querySelector('[data-requires-chip]')).toBeNull();
      await fireEvent.click(toggle);
      expect(ontoggle).toHaveBeenLastCalledWith('last', true);
      // The card shows what the node says: the switch turns only when the stored value comes back.
      expect(toggle).toHaveAttribute('aria-checked', 'false');
      await view.rerender({ nodes: [first, { ...prompt, requiresSuccess: true }] });
      expect(within(view.container).getByRole('switch', { name: 'Last run must succeed' })).toHaveAttribute('aria-checked', 'true');
      expect(view.container.querySelector('[data-requires-chip]')).toHaveTextContent('✓ must succeed');
      view.unmount();
    }
  });

  it('no switch on a step of a run: it says in plain text that it runs only after a success', () => {
    const ran: ChainNode = { ...waiting, requiresSuccess: true };
    const view = render(ChainGraph, { label: 'Run', nodes: [first, ran, { ...joined, order: 3 }], edges, lanes, initialView: 'list' });
    expect(within(view.container).queryByRole('switch')).toBeNull();
    expect(within(view.container).getAllByText('Runs only if the previous step succeeded')).toHaveLength(1);
    // The Flow node has no room for it: the arrow into it says the same.
    const flow = render(ChainNodeView, { id: ran.id, data: { node: { ...ran, canToggle: true } }, selected: false, standalone: true });
    expect(within(flow.container).queryByRole('switch')).toBeNull();
    expect(within(flow.container).queryByText('Runs only if the previous step succeeded')).toBeNull();
  });

  it('gives the name of a step a target of 44 px on a phone, in every card', () => {
    for (const [name, inside] of Object.entries(renderings(first)))
      expect(within(card(inside)).getByRole('link', { name: new RegExp(first.label) }), name).toHaveClass('max-tab:min-h-11');
  });

  it('lets the duration and the usage-limit wait go under the links of a list card, whole', () => {
    const waited = [{ ...first, wait: '1 m 20 s' }, reader, joined, waiting];
    for (const initialView of ['list', 'flow'] as const) {
      const view = render(ChainGraph, { label: 'Run', nodes: waited, edges, lanes, initialView });
      const item = within(view.container).getAllByRole('listitem', { name: new RegExp(`^${first.label}`) })[0];
      const times = item.querySelector<HTMLElement>('[data-step-times]')!;
      expect(times.parentElement).toHaveClass('flex-wrap', 'max-w-full');
      // Each of the two times stays whole; only the space between them may break.
      const parts = [...times.children];
      expect(parts.map((part) => part.textContent)).toEqual(['12 s', '· usage-limit wait 1 m 20 s']);
      for (const part of parts) expect(part).toHaveClass('whitespace-nowrap');
      expect(times.textContent).toBe('12 s · usage-limit wait 1 m 20 s');
    }
  });
});
