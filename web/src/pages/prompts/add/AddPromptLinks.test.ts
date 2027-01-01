import { get } from 'svelte/store';
import { render, screen, waitFor, within } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { dismiss, notices } from '../../../lib/notices';
import type { NextRun } from '../../../lib/runs/hours';
import { now } from '../chain/test-data';
import AddPrompt from './AddPrompt.svelte';
import { api, empty, json, props, queued, sent, tail } from './test-fixtures';

const zero = '0001-01-01T00:00:00Z';
const open: NextRun = { read: true, at: '2026-12-27T00:00:00Z', timezone: 'UTC', hours: { open: true, closes: '2026-12-26T07:30:00Z' } };
const building = { run: '2026-12-26_0000', step: '2a-build.md', chain: 'a', number: 2, status: 'running', started: '2026-12-26T00:14:00Z', next: zero };
const link = { run: building.run, step: building.step };
const running = { ...empty, steps: [building] };
const markdown = new File(['# Tests'], 'tests.md', { type: 'text/markdown' });
const pick = (name: string) => screen.getAllByRole('button', { name }).at(-1)!;
const whatItWaitsFor = () => screen.getByRole('region', { name: 'What it waits for' });

beforeEach(() => {
  // Only the date stands still, in the night of the step that runs: a time of the same day is said without its day.
  vi.useFakeTimers({ toFake: ['Date'], now });
  location.hash = '#prompts/add';
  vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} });
  vi.stubGlobal('fetch', api({ code: 'after', after: ['2a-build.md'] }));
});

afterEach(() => {
  for (const notice of get(notices)) dismiss(notice.id);
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

describe('Add a prompt after a step that already runs', () => {
  it('offers the step with where it stands, and adds the prompt with the link to it', async () => {
    const user = userEvent.setup();
    const ondone = vi.fn();
    render(AddPrompt, { props: props({ queue: running, next: open, ondone }) });

    // A step that runs can be picked, and nobody has to: without a pick the prompt runs on its own.
    await waitFor(() => expect(within(whatItWaitsFor()).getAllByText(/Running since 00:14/).length).toBeGreaterThan(0));
    expect(screen.queryByRole('switch')).toBeNull();
    await user.click(screen.getByRole('button', { name: 'Upload' }));
    await user.upload(screen.getByLabelText('Choose a Markdown file'), markdown);
    await waitFor(() => expect(whatItWaitsFor()).toHaveTextContent('Waits for nothing.'));
    expect(screen.getByRole('button', { name: 'Add to queue' })).toBeEnabled();
    expect(sent('POST', '/api/queue').at(-1)).toEqual({ name: 'tests.md', content: '# Tests', new_chain: true, require_run: true, dry_run: true });
    await user.click(pick('Run after 2a-build.md'));

    await waitFor(() => expect(whatItWaitsFor()).toHaveTextContent('Runs after 2a-build.md finishes, as the next step of its chain.'));
    await waitFor(() => expect(screen.getByRole('status', { name: 'When it starts' })).toHaveTextContent('Starts after 2a-build.md.'));
    await user.click(screen.getByRole('button', { name: 'Add to queue' }));
    await waitFor(() => expect(ondone).toHaveBeenCalledWith('chain'));
    expect(sent('POST', '/api/queue').at(-1)).toEqual({ name: 'tests.md', content: '# Tests', after: [], after_steps: [link], require_run: true, dry_run: false });
  });

  it('sends requires_success once the switch is on, and not after the pick is taken back', async () => {
    const user = userEvent.setup();
    const ondone = vi.fn();
    render(AddPrompt, { props: props({ queue: running, next: open, ondone }) });
    await user.click(screen.getByRole('button', { name: 'Upload' }));
    await user.upload(await screen.findByLabelText('Choose a Markdown file'), markdown);
    expect(screen.queryByRole('switch')).toBeNull();

    await user.click(pick('Run after 2a-build.md'));
    const toggle = () => within(whatItWaitsFor()).getByRole('switch', { name: 'Last run must succeed' });
    expect(toggle()).toHaveAttribute('aria-checked', 'false');
    expect(within(whatItWaitsFor()).getByText('On: skipped if the step before it fails. Off: it runs anyway.')).toBeVisible();
    await waitFor(() => expect(sent('POST', '/api/queue').at(-1)).toEqual({ name: 'tests.md', content: '# Tests', after: [], after_steps: [link], require_run: true, dry_run: true }));
    await user.click(toggle());
    expect(toggle()).toHaveAttribute('aria-checked', 'true');
    await waitFor(() => expect(sent('POST', '/api/queue').at(-1)).toMatchObject({ after_steps: [link], requires_success: true, dry_run: true }));

    // Taking the pick back takes the setting back: the prompt waits for nothing.
    await user.click(pick('Run after 2a-build.md'));
    expect(screen.queryByRole('switch')).toBeNull();
    await waitFor(() => expect(sent('POST', '/api/queue').at(-1)).toEqual({ name: 'tests.md', content: '# Tests', new_chain: true, require_run: true, dry_run: true }));
    await user.click(pick('Run after 2a-build.md'));
    expect(toggle()).toHaveAttribute('aria-checked', 'false');
    await user.click(toggle());
    await waitFor(() => expect(screen.getByRole('button', { name: 'Add to queue' })).toBeEnabled());
    await user.click(screen.getByRole('button', { name: 'Add to queue' }));
    await waitFor(() => expect(ondone).toHaveBeenCalledWith('chain'));
    expect(sent('POST', '/api/queue').at(-1)).toEqual({ name: 'tests.md', content: '# Tests', after: [], after_steps: [link], requires_success: true, require_run: true, dry_run: false });
  });

  it('shows what NightAgent will store for a prompt that says so itself, and sends off once it is turned off', async () => {
    // The front matter of the prompt says requires_success: true, so NightAgent answers true unless told otherwise.
    const others = api({ code: 'after', after: ['2a-build.md'] });
    vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      if (!new URL(String(input)).pathname.endsWith('/api/queue') || init?.method !== 'POST') return others(input, init);
      const asked = JSON.parse(String(init.body)).requires_success;
      return json({ entry: { ...tail, requires_success: asked ?? true, when: { code: 'after', after: ['2a-build.md'] } }, queue: queued });
    }));
    const user = userEvent.setup();
    const ondone = vi.fn();
    render(AddPrompt, { props: props({ queue: running, next: open, ondone }) });
    await user.click(screen.getByRole('button', { name: 'Upload' }));
    await user.upload(await screen.findByLabelText('Choose a Markdown file'), markdown);
    await user.click(pick('Run after 2a-build.md'));
    const toggle = () => within(whatItWaitsFor()).getByRole('switch', { name: 'Last run must succeed' });

    // Untouched: nothing is sent, and the switch shows the answer.
    await waitFor(() => expect(toggle()).toHaveAttribute('aria-checked', 'true'));
    expect(sent('POST', '/api/queue').at(-1)).toEqual({ name: 'tests.md', content: '# Tests', after: [], after_steps: [link], require_run: true, dry_run: true });

    await user.click(toggle());
    expect(toggle()).toHaveAttribute('aria-checked', 'false');
    await waitFor(() => expect(sent('POST', '/api/queue').at(-1)).toMatchObject({ after_steps: [link], requires_success: false, dry_run: true }));
    await waitFor(() => expect(screen.getByRole('button', { name: 'Add to queue' })).toBeEnabled());
    expect(toggle()).toHaveAttribute('aria-checked', 'false');
    await user.click(screen.getByRole('button', { name: 'Add to queue' }));
    await waitFor(() => expect(ondone).toHaveBeenCalledWith('chain'));
    expect(sent('POST', '/api/queue').at(-1)).toEqual({ name: 'tests.md', content: '# Tests', after: [], after_steps: [link], requires_success: false, require_run: true, dry_run: false });
  });

  it('joins a step of a run and a prompt of the queue', async () => {
    const user = userEvent.setup();
    render(AddPrompt, { props: props({ queue: { ...queued, steps: [building] }, next: open }) });

    await user.click(screen.getByRole('button', { name: 'Upload' }));
    await user.upload(await screen.findByLabelText('Choose a Markdown file'), markdown);
    await user.click(pick('Run after 2a-build.md'));
    await user.click(pick('Run after 1a first.md'));

    await waitFor(() => expect(whatItWaitsFor()).toHaveTextContent('A join. It waits for 2a-build.md and 1a, then starts a new session given every one of their answers.'));
    expect(sent('POST', '/api/queue').at(-1)).toMatchObject({ after: [tail.id], after_steps: [link], dry_run: true });
  });

  it('says in the list of a phone where each one stands: the step of the run and the last prompt of a chain', async () => {
    const ahead = { ...tail, when: { code: 'next' as const, behind: building.run } };
    render(AddPrompt, { props: props({ queue: { ...queued, entries: [ahead], steps: [building] }, next: open }) });

    const rows = (await screen.findAllByRole('button', { name: /^Run after / })).filter((row) => row.classList.contains('min-h-14'));
    expect(rows).toHaveLength(2);
    expect(rows[0]).toHaveTextContent('run 2026-12-26_0000 · Running since 00:14');
    expect(rows[1]).toHaveTextContent('1 step · last · Next');
  });

  it('lets go of a step that ended while the form was open', async () => {
    const user = userEvent.setup();
    const view = render(AddPrompt, { props: props({ queue: running, next: open }) });
    await user.click(screen.getByRole('button', { name: 'Upload' }));
    await user.upload(await screen.findByLabelText('Choose a Markdown file'), markdown);
    await user.click(pick('Run after 2a-build.md'));
    await waitFor(() => expect(screen.getByRole('button', { name: 'Add to queue' })).toBeEnabled());

    await view.rerender(props({ queue: { ...empty, revision: 'bbbbbbbbbbbbbbbb', steps: [] }, next: open }));
    await waitFor(() => expect(screen.queryByRole('button', { name: 'Run after 2a-build.md' })).toBeNull());
    await waitFor(() => expect(whatItWaitsFor()).toHaveTextContent('Waits for nothing.'));
    expect(sent('POST', '/api/queue').at(-1)).toMatchObject({ new_chain: true, dry_run: true });
  });
});
