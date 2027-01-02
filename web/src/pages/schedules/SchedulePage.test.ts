import { render, screen, waitFor, within } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { get } from 'svelte/store';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { dismiss, notices } from '../../lib/notices';
import SchedulePage from './SchedulePage.svelte';
import SchedulesPage from './SchedulesPage.svelte';

const capabilities = { enabled: true, scripts_enabled: true, service_timezone: 'UTC', default_time: '09:00', scan_issues: [] };

function json(body: unknown, status = 200, headers: Record<string, string> = {}) {
  return new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json', ...headers } });
}

function frozenSchedule(definition: object, etag: string): Response {
  return {
    ok: true,
    headers: new Headers({ ETag: etag }),
    json: async () => definition
  } as Response;
}

function definition(enabled: boolean, prompt: string, timezone = 'UTC') {
  return Object.freeze({
    id: 'build-check',
    prompt,
    settings: Object.freeze({
      version: 1,
      name: 'Build check',
      enabled,
      timezone,
      schedule: Object.freeze({ type: 'daily', at: '09:00' })
    })
  });
}

function summary(enabled: boolean) {
  return {
    id: 'build-check', name: 'Build check', revision: 'one', enabled, timezone: 'UTC', type: 'daily',
    summary: 'Daily at 09:00', state: enabled ? 'scheduled' : 'disabled', next_at: enabled ? '2026-12-25T09:00:00Z' : '', last_run: null, issue: null
  };
}

function ifMatch(init?: RequestInit): string | null {
  return new Headers(init?.headers).get('If-Match');
}

afterEach(() => {
  for (const notice of get(notices)) dismiss(notice.id);
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

describe.each([
  { action: 'Enable', initial: false, wanted: true },
  { action: 'Disable', initial: true, wanted: false }
])('refused $action on the schedule page', ({ action, initial, wanted }) => {
  it('keeps the wish and retries with the refreshed definition and ETag', async () => {
    const oldDefinition = definition(initial, '# Original');
    const concurrentDefinition = definition(initial, '# Changed elsewhere', 'Europe/Paris');
    const savedDefinition = definition(wanted, '# Changed elsewhere', 'Europe/Paris');
    const puts: RequestInit[] = [];
    let reads = 0;
    vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      if (url.endsWith('/api/schedules/build-check/status')) return json(summary(initial));
      if (url.endsWith('/api/schedules/build-check/runs')) return json({ items: [], next_cursor: '' });
      if (url.endsWith('/api/schedules/build-check') && init?.method === 'PUT') {
        puts.push(init);
        return puts.length === 1
          ? json({ error: 'This schedule changed since it was opened.', code: 'revision_changed', retryable: false }, 412)
          : json({});
      }
      if (url.endsWith('/api/schedules/build-check')) {
        reads += 1;
        if (reads === 1) return frozenSchedule(oldDefinition, '"one"');
        if (reads === 2) return frozenSchedule(concurrentDefinition, '"two"');
        return frozenSchedule(savedDefinition, '"three"');
      }
      return json({});
    }));
    location.hash = '#schedules/build-check';
    render(SchedulePage);
    const user = userEvent.setup();

    expect(await screen.findByRole('heading', { name: 'Past runs', level: 2 })).toBeVisible();
    await user.click(await screen.findByRole('button', { name: action }));
    let dialog = screen.getByRole('alertdialog', { name: `${action} schedule` });
    await user.click(within(dialog).getByRole('button', { name: action }));

    await waitFor(() => expect(reads).toBe(2));
    dialog = screen.getByRole('alertdialog', { name: `${action} schedule` });
    expect(await within(dialog).findByRole('alert')).toHaveTextContent('The schedule could not be changed. This schedule changed since it was opened.');
    expect(get(notices)).toEqual([]);
    expect(within(dialog).getByRole('button', { name: action })).toBeEnabled();
    expect(screen.getAllByRole('button', { name: action })).toHaveLength(2);

    await user.click(within(dialog).getByRole('button', { name: action }));
    await waitFor(() => expect(puts).toHaveLength(2));
    expect(ifMatch(puts[1])).toBe('"two"');
    expect(JSON.parse(String(puts[1].body))).toMatchObject({
      prompt: '# Changed elsewhere',
      settings: { enabled: wanted, timezone: 'Europe/Paris' }
    });
    expect(concurrentDefinition.settings.enabled).toBe(initial);
  });
});

describe.each([
  { action: 'Enable', initial: false, wanted: true },
  { action: 'Disable', initial: true, wanted: false }
])('refused $action on the schedules list', ({ action, initial, wanted }) => {
  it('keeps the wish through polling and retries with a fresh definition and ETag', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const firstDefinition = definition(initial, '# Original');
    const concurrentDefinition = definition(wanted, '# Changed elsewhere', 'Europe/Paris');
    const puts: RequestInit[] = [];
    let lists = 0;
    let reads = 0;
    vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      if (url.includes('/api/schedules?')) {
        lists += 1;
        return json({ capabilities, items: [summary(lists === 1 ? initial : wanted)], next_cursor: '' });
      }
      if (url.endsWith('/api/schedules/build-check') && init?.method === 'PUT') {
        puts.push(init);
        return puts.length === 1
          ? json({ error: 'This schedule changed since it was opened.', code: 'revision_changed', retryable: false }, 412)
          : json({});
      }
      if (url.endsWith('/api/schedules/build-check')) {
        reads += 1;
        return reads === 1
          ? frozenSchedule(firstDefinition, '"one"')
          : frozenSchedule(concurrentDefinition, '"two"');
      }
      return json({});
    }));
    location.hash = '#schedules';
    render(SchedulesPage);
    const user = userEvent.setup();

    await screen.findAllByRole('switch', { name: 'Build check enabled' });
    await user.click(screen.getAllByRole('switch', { name: 'Build check enabled' })[0]);
    let dialog = screen.getByRole('alertdialog', { name: `${action} schedule` });
    await vi.advanceTimersByTimeAsync(5000);
    await waitFor(() => expect(lists).toBeGreaterThan(1));
    expect(screen.getByRole('alertdialog', { name: `${action} schedule` })).toBeVisible();

    await user.click(within(dialog).getByRole('button', { name: action }));
    await waitFor(() => expect(puts).toHaveLength(1));
    dialog = screen.getByRole('alertdialog', { name: `${action} schedule` });
    expect(await within(dialog).findByRole('alert')).toHaveTextContent('The schedule could not be changed. This schedule changed since it was opened.');
    expect(get(notices)).toEqual([]);
    await user.click(within(dialog).getByRole('button', { name: action }));

    await waitFor(() => expect(puts).toHaveLength(2));
    expect(ifMatch(puts[1])).toBe('"two"');
    expect(JSON.parse(String(puts[1].body))).toMatchObject({
      prompt: '# Changed elsewhere',
      settings: { enabled: wanted, timezone: 'Europe/Paris' }
    });
    expect(concurrentDefinition.settings.enabled).toBe(wanted);
  });
});
