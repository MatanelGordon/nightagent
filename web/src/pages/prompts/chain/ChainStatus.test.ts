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
    expect(screen.getByRole('status')).toHaveTextContent(`Working hours open Sun 27 Dec 18:30 UTC. ${words} Open settings`);
  });

  it('says them while the hours are open, and before what Run now starts', () => {
    render(ChainStatus, { next: withRows(open, ['Every day 09:00-09:00']), takes: 'every prompt of the chain' });
    expect(week()).toHaveTextContent(/^Every day 24 hours from 09:00\.$/);
    expect(screen.getByRole('status')).toHaveTextContent(/Every day 24 hours from 09:00\. Run now starts every prompt of the chain\. Open settings$/);
  });

  it('says nothing about the week without rows from the status', () => {
    const view = render(ChainStatus, { next: closed });
    expect(week()).toBeNull();
    expect(screen.getByRole('status')).toHaveTextContent(/^Working hours open Sun 27 Dec 00:00 UTC\. Open settings$/);
    view.unmount();
    render(ChainStatus, { next: withRows(noDays, []) });
    expect(week()).toBeNull();
    expect(screen.getByRole('status')).toHaveTextContent(/^No weekday is chosen for the working hours\. Open settings$/);
  });

  it('leaves the words out while a run works', () => {
    render(ChainStatus, { next: withRows(open), runs: [working] });
    expect(week()).toBeNull();
  });
});
