import { render, screen, within } from '@testing-library/svelte';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { HistoryStep } from '../run/presentation';
import StepPage from './StepPage.svelte';

const zero = '0001-01-01T00:00:00Z';
const step: HistoryStep = {
  name: '1a-work.md', chain: 'a', slug: 'work', status: 'done', attempts: 1, failures: 0, waits: 1,
  started: '2026-12-21T22:39:04Z', finished: '2026-12-21T22:45:52Z', next: zero, events: [], options: {}
};

async function showStep(more: Partial<HistoryStep> = {}) {
  const run = { id: '2026-12-21_2239', started: step.started, finished: step.finished, stop: zero, cutoff: zero, paused: false, steps: [{ ...step, ...more }] };
  window.location.hash = `#step/${run.id}/${step.name}`;
  const fetcher = vi.fn(async () => Response.json({ runs: [run], next: '', timezone: 'UTC', healthy: true }));
  render(StepPage, { fetcher, poll: false, connect: () => (async function* () {})() });
  return within((await screen.findByRole('heading', { name: step.name })).closest('header')!);
}

afterEach(() => { window.location.hash = ''; });

describe('StepPage', () => {
  it('never breaks a run name inside itself', async () => {
    const header = await showStep({ rerun_of: { run: '2026-12-20_2239', step: '1a-work.md' } });

    expect(header.getByRole('link', { name: '2026-12-21_2239' })).toHaveClass('whitespace-nowrap');
    expect(header.getByText('2026-12-20_2239')).toHaveClass('whitespace-nowrap');
    expect(header.getByRole('link', { name: '2026-12-20_2239/1a-work.md' })).toHaveAttribute('href', '#step/2026-12-20_2239/1a-work.md');
  });

  it('starts the note under a button without a frame where its icon starts', async () => {
    const header = await showStep();
    const rerun = header.getByRole('button', { name: 'Rerun chain from here' });

    expect(rerun).toHaveClass('btn-quiet');
    expect(rerun.parentElement).toHaveClass('[&:has(>.btn-quiet)>span]:pl-2.5');
    expect(rerun.nextElementSibling).toHaveTextContent('Runs now, in this run');
  });

  it('says that a step went on in the chain, and offers nothing that would run it a second time', async () => {
    const header = await showStep({ status: 'moved', attempts: 0, started: zero, finished: '2026-12-21T22:45:52Z' });

    expect(header.getByRole('status')).toHaveTextContent('Went on in the chain');
    expect(header.getByRole('link', { name: 'See it on the chain' })).toHaveAttribute('href', '#prompts');
    for (const name of ['Retry', 'Rerun chain from here', 'Cancel']) expect(header.queryByRole('button', { name })).toBeNull();
    expect(header.queryByRole('link', { name: 'Run again' })).toBeNull();
  });

  it.each([[1, '1 retry', '1 day'], [2, '2 retries', '2 days']])('counts %i in words that fit', async (count, retries, days) => {
    const header = await showStep({ waits: count, output: { state: 'removed', at: '', keep_days: count } });

    expect(screen.getByText(retries)).toBeInTheDocument();
    expect(header.getByText(`Removed after ${days}.`)).toBeVisible();
  });
});
