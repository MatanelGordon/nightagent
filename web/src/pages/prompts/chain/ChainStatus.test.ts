import { render, screen } from '@testing-library/svelte';
import { describe, expect, it } from 'vitest';
import type { NextRun } from '../../../lib/runs/hours';
import ChainStatus from './ChainStatus.svelte';
import { closed, noDays, open, working } from './test-data';

const windows = ['Sun-Thu 18:30-07:30', 'Fri-Sat 00:00-23:00'];
const words = 'Sun–Thu 18:30–07:30, Fri–Sat 00:00–23:00.';
const week = () => document.querySelector('[data-week-words]');
const withRows = (next: NextRun, rows = windows): NextRun => ({ ...next, hours: { open: false, ...next.hours, windows: rows } });

describe('ChainStatus', () => {
  it('says the hours of the week in short words after when they open', () => {
    render(ChainStatus, { next: withRows({ ...closed, at: '2026-12-27T18:30:00Z' }) });
    expect(week()).toHaveTextContent(new RegExp(`^${words.replace('.', '\\.')}$`));
    expect(screen.getByRole('status')).toHaveTextContent(`Queued prompts start Sun 27 Dec 18:30 UTC. ${words} Open settings`);
  });

  it('says them while the hours are open, and before what Run now starts', () => {
    render(ChainStatus, { next: withRows(open, ['Every day 09:00-09:00']), takes: 'every prompt of the queue' });
    expect(week()).toHaveTextContent(/^Every day, all day\.$/);
    expect(screen.getByRole('status')).toHaveTextContent(/Every day, all day\. Run now starts every prompt of the queue\. Open settings$/);
  });

  it('describes an all-day window without its clock range', () => {
    render(ChainStatus, { next: withRows(open, ['Every day 00:00-23:59']) });
    expect(screen.getByRole('status')).toHaveTextContent('Queued prompts start immediately.');
    expect(week()).toHaveTextContent('Every day, all day.');
    expect(week()).not.toHaveTextContent('00:00–23:59');
  });

  it('says nothing about the week without rows from the status', () => {
    const view = render(ChainStatus, { next: closed });
    expect(week()).toBeNull();
    expect(screen.getByRole('status')).toHaveTextContent(/^Queued prompts start Sun 27 Dec 00:00 UTC\. Open settings$/);
    view.unmount();
    render(ChainStatus, { next: withRows(noDays, []) });
    expect(week()).toBeNull();
    expect(screen.getByRole('status')).toHaveTextContent(/^No weekday is chosen for the working hours\. Open settings$/);
  });

  it('shows zero completed progress while a single step is running', () => {
    const run = { ...working, steps: [{ ...working.steps[0], status: 'running' as const }] };
    render(ChainStatus, { next: open, runs: [run] });
    const bar = screen.getByRole('progressbar', { name: 'Steps finished' });
    expect(bar).toHaveAttribute('aria-valuenow', '0');
    expect(bar).toHaveAttribute('aria-valuemax', '1');
    expect(bar.querySelector('[data-finished]')).toHaveStyle('width: 0%');
    expect(bar.querySelector('[data-in-flight]')).toHaveStyle('width: 50%');
  });

  it('outlines the track so its empty part shows on the page ground', () => {
    render(ChainStatus, { next: open, runs: [working] });
    expect(screen.getByRole('progressbar', { name: 'Steps finished' })).toHaveClass('ring-1', 'ring-inset', 'ring-line-strong');
  });

  it('draws failed steps red, not as progress that went well', () => {
    const steps = (['done', 'failed', 'pending', 'pending'] as const).map((status, index) => ({ ...working.steps[0], name: `${index}.md`, status }));
    render(ChainStatus, { next: open, runs: [{ ...working, steps }] });
    const failed = screen.getByRole('progressbar', { name: 'Steps finished' }).querySelector('[data-failed]');
    expect(failed).toHaveClass('bg-bad');
    expect(failed).toHaveStyle({ left: '25%', width: '25%' });
  });

  it('leaves the words out while a run works', () => {
    render(ChainStatus, { next: withRows(open), runs: [working] });
    expect(week()).toBeNull();
  });
});
