import { render, screen } from '@testing-library/svelte';
import { describe, expect, it } from 'vitest';
import { clock } from '../format';
import Timeline from './Timeline.svelte';

describe('Timeline', () => {
  it('renders an accessible ordered history with state vocabulary', () => {
    render(Timeline, { props: { label: 'Step timeline', events: [
      { at: '2026-12-21T22:39:02Z', status: 'queued', title: 'Queued', note: 'From the inbox.' },
      { at: '2026-12-21T22:39:04Z', status: 'running', title: 'Running' },
      { at: '2026-12-22T00:44:43Z', status: 'failed', title: 'Failed', note: 'Reached max turns.' }
    ] } });
    expect(screen.getByRole('list', { name: 'Step timeline' })).toBeVisible();
    expect(screen.getByText('Reached max turns.')).toBeVisible();
    expect(screen.getAllByRole('time')[0]).toHaveTextContent(clock('2026-12-21T22:39:02Z', { seconds: true }));
  });

  it('announces an empty timeline', () => {
    render(Timeline, { props: { label: 'Run events', events: [] } });
    expect(screen.getByRole('status')).toHaveTextContent('No events yet');
  });
});
