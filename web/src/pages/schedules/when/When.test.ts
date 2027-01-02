import { render, screen } from '@testing-library/svelte';
import { describe, expect, it } from 'vitest';
import When from './When.svelte';
import type { WhenView } from './describe';

const days = [false, true, true, true, true, true, false];
const show = (view: WhenView, props: { compact?: boolean; errorId?: string; zone?: string } = {}) => render(When, { view, ...props });

describe('When', () => {
  it('shows the days of a weekly rule as letters, and says the sentence on a card', () => {
    const { container } = show({ kind: 'weekly', sentence: 'Monday to Friday at 23:00', days, time: '23:00' });
    expect(screen.getByText('Monday to Friday at 23:00')).not.toHaveClass('sr-only');
    const letters = container.querySelectorAll('[data-on]');
    expect(letters).toHaveLength(7);
    expect([...letters].map((letter) => letter.textContent).join('')).toBe('SMTWTFS');
    expect(letters[1]).toHaveClass('font-bold');
    expect(letters[0]).not.toHaveClass('font-bold');
    expect(letters[1].closest('[aria-hidden="true"]')).not.toBeNull();
    expect(screen.getByText('23:00')).toHaveClass('font-mono');
  });

  it('leaves the sentence of a day line to a screen reader in the table', () => {
    show({ kind: 'daily', sentence: 'Every day at 00:00', days: days.map(() => true), time: '00:00' }, { compact: true });
    expect(screen.getByText('Every day at 00:00')).toHaveClass('sr-only');
  });

  it('shows the sentence and a strip of an interval, and the strip is hidden from a screen reader', () => {
    const { container } = show({ kind: 'interval', sentence: 'Every 6 hours', strip: [0, 360, 720, 1080] });
    expect(screen.getByText('Every 6 hours')).toBeVisible();
    const strip = container.querySelector('[data-strip]')!;
    expect(strip).toHaveAttribute('aria-hidden', 'true');
    expect(strip.querySelectorAll('span.bg-accent')).toHaveLength(4);
    expect(strip).toHaveTextContent('0006121824');
  });

  it('draws a busy interval as stripes without marks', () => {
    const { container } = show({ kind: 'interval', sentence: 'Every 10 minutes', dense: true });
    const strip = container.querySelector('[data-strip]')!;
    expect(strip.querySelector('.stripes')).not.toBeNull();
    expect(strip.querySelectorAll('span.bg-accent')).toHaveLength(0);
  });

  it('shows a cron in words with its expression in mono, or the expression alone', () => {
    const { container, unmount } = show({ kind: 'cron', sentence: 'Every 15 minutes', code: '*/15 * * * *' });
    expect(screen.getByText('Every 15 minutes')).toBeVisible();
    expect(screen.getByText('*/15 * * * *')).toHaveClass('font-mono', 'break-all');
    unmount();
    const bare = show({ kind: 'cron', sentence: '', code: '@daily' });
    expect(screen.getByText('@daily')).toBeVisible();
    expect(bare.container.querySelector('p')).toBeNull();
    expect(container).toBeTruthy();
  });

  it('shows next.js for a script and a dash for a rule it cannot read', () => {
    const script = show({ kind: 'script', sentence: 'When its script says' });
    expect(screen.getByText('When its script says')).toBeVisible();
    expect(screen.getByText('next.js')).toHaveClass('font-mono');
    script.unmount();
    show({ kind: 'unknown', sentence: '' });
    expect(screen.getByText('—')).toBeVisible();
  });

  it('shows the offset with the zone as its title, only when there is one', () => {
    const view: WhenView = { kind: 'interval', sentence: 'Every 6 hours', strip: [0], offset: 'GMT+5:30' };
    const first = show(view, { zone: 'Asia/Kolkata' });
    expect(screen.getByText('GMT+5:30')).toHaveAttribute('title', 'Asia/Kolkata');
    first.unmount();
    show({ ...view, offset: undefined });
    expect(screen.queryByText(/GMT/)).toBeNull();
  });

  it('shows the error in the normal text colour, in a box, with a word for a screen reader', () => {
    const { container } = show({ kind: 'cron', sentence: '', code: '0 25 * * *', error: 'The hour field "25" is invalid.' }, { errorId: 'schedule-error-a' });
    const box = container.querySelector('#schedule-error-a')!;
    expect(box).toHaveClass('text-fg', 'border-bad/60');
    expect(box).not.toHaveClass('text-bad');
    expect(box).toHaveTextContent('Problem: The hour field "25" is invalid.');
    expect(box.querySelector('.sr-only')).toHaveTextContent('Problem:');
    expect(box.querySelector('use')).toHaveAttribute('href', '#i-warn');
  });
});
