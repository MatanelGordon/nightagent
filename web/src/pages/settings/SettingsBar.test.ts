import { fireEvent, render, screen, within } from '@testing-library/svelte';
import { afterEach, describe, expect, it, vi } from 'vitest';
import SettingsPage from './SettingsPage.svelte';

const values = {
  schedule: { windows: [], days: [], start: '17:00', stop_after: '', timezone: 'UTC' },
  logs: { level: 'info', file_mb: 10, keep_days: 30, total_mb: 200, step_max_mb: 200, step_keep_days: 7 },
  budget: { retry_minutes: 5, backoff: '15s' }
};
function service() {
  vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL) => {
    const path = new URL(String(input)).pathname.replace('/api/', '');
    if (path === 'settings') return Response.json({ values, etag: '"1"', environment: {}, harness_presets: [] });
    return Response.json({ start: { ok: true } });
  }));
}
const unit = (key: string) => document.querySelector(`[data-key="${key}"]`)?.parentElement?.querySelector('[data-unit]')?.textContent;

afterEach(() => { vi.unstubAllGlobals(); window.location.hash = ''; });

describe('Settings', () => {
  it('shows Save and Discard before any edit, and they wait for a change', async () => {
    service();
    render(SettingsPage);
    const bar = await screen.findByRole('region', { name: 'Save settings' });
    expect(bar).toHaveTextContent('No changes');
    expect(within(bar).getByRole('button', { name: 'Save' })).toBeDisabled();
    expect(within(bar).getByRole('button', { name: 'Discard' })).toBeDisabled();
    await fireEvent.click(screen.getByRole('tab', { name: 'Logs' }));
    await fireEvent.input(document.querySelector('[data-key="logs.keep_days"]')!, { target: { value: '31' } });
    const changed = screen.getByRole('region', { name: 'Unsaved changes' });
    expect(within(changed).getByRole('button', { name: 'Save' })).toBeEnabled();
    expect(within(changed).getByRole('button', { name: 'Discard' })).toBeEnabled();
  });

  it('shows the unit beside every number that has one, and none where the value says it', async () => {
    service();
    render(SettingsPage);
    await fireEvent.click(await screen.findByRole('tab', { name: 'Logs' }));
    expect(['file_mb', 'keep_days', 'total_mb', 'step_max_mb', 'step_keep_days'].map((key) => unit(`logs.${key}`))).toEqual(['MB', 'days', 'MB', 'MB', 'days']);
    await fireEvent.click(screen.getByRole('tab', { name: 'Budget & retries' }));
    expect(unit('budget.retry_minutes')).toBe('minutes');
    expect(unit('budget.backoff')).toBeUndefined();
  });

  it('opens the section of the address and gives each section its own', async () => {
    service();
    window.location.hash = '#settings/logs';
    render(SettingsPage);
    expect(await screen.findByRole('tab', { name: 'Logs' })).toHaveAttribute('aria-selected', 'true');
    await fireEvent.click(screen.getByRole('tab', { name: 'Server' }));
    expect(window.location.hash).toBe('#settings/server');
  });
});
