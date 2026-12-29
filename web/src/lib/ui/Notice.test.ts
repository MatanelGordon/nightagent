import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { render, screen, within } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import NoticeHarness from './NoticeHarness.svelte';

// The pages whose error banners are the shared Notice. A page joins the list when its banners are moved.
const moved = [
  'pages/run/RunPage.svelte',
  'pages/step/StepPage.svelte',
  'pages/runs/RunsPage.svelte',
  'pages/runs/prompts/HistoryDetails.svelte',
  'pages/viewer/ViewerPage.svelte',
  'pages/schedules/SchedulesPage.svelte',
  'pages/schedules/SchedulePage.svelte',
  'pages/settings/SettingsPage.svelte',
  'pages/settings/ConnectSettings.svelte',
  'pages/settings/HookSettings.svelte',
  'pages/settings/ModelsSettings.svelte',
  'pages/settings/SourcesSettings.svelte',
  'pages/settings/folders/FoldersSettings.svelte',
  'pages/settings/folders/HistorySettings.svelte',
];

describe('Notice', () => {
  it('is an alert with the text of the page', () => {
    render(NoticeHarness, { text: 'The runs could not be read.' });
    const alert = screen.getByRole('alert');
    expect(alert).toHaveTextContent('The runs could not be read.');
    expect(alert).toHaveClass('rounded-panel', 'border-bad/40', 'px-4', 'py-3', 'mt-4');
    expect(within(alert).queryByRole('button')).toBeNull();
  });

  it('offers its action as a button', async () => {
    const onclick = vi.fn();
    render(NoticeHarness, { text: 'The runs could not be read.', action: 'Try again', onclick });
    await userEvent.setup().click(within(screen.getByRole('alert')).getByRole('button', { name: 'Try again' }));
    expect(onclick).toHaveBeenCalledTimes(1);
  });

  it('is the only error banner of the moved pages', () => {
    for (const file of moved) {
      const source = readFileSync(resolve(process.cwd(), 'src', file), 'utf8');
      const written = source.match(/<[a-z]+[^>]*class="[^"]*(?:border-bad|\bpanel\b)[^"]*"[^>]*role="alert"|<[a-z]+[^>]*role="alert"[^>]*class="[^"]*border-bad/g) || [];
      expect(written, file).toEqual([]);
    }
  });
});
