import { fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import NewSchedulePage from './NewSchedulePage.svelte';

const capabilities = { enabled: true, scripts_enabled: true, service_timezone: 'UTC', default_time: '09:00', scan_issues: [] };
const json = (body: unknown, status = 200) => Response.json(body, { status });

describe('schedule editor', () => {
  beforeEach(() => {
    location.hash = '#schedules/new';
    vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      if (url.includes('/api/schedules?')) return json({ capabilities, items: [], next_cursor: '' });
      if (url.endsWith('/api/schedules/preview')) return json({ occurrences: [], warnings: [] });
      return json({}, init?.method === 'POST' ? 201 : 200);
    }));
  });
  afterEach(() => vi.unstubAllGlobals());

  it.each([true, false])('creates a new schedule with Enabled = %s', async (enabled) => {
    const user = userEvent.setup();
    render(NewSchedulePage);
    const toggle = await screen.findByRole('switch', { name: 'Enabled' });
    expect(toggle).toHaveAttribute('aria-checked', 'true');
    if (!enabled) await user.click(toggle);
    await user.type(screen.getByLabelText('Name'), 'Review');
    await user.type(screen.getByLabelText('Prompt'), 'Work');
    await user.click(screen.getByRole('button', { name: 'Create schedule' }));
    const post = vi.mocked(fetch).mock.calls.find(([url, init]) => String(url).endsWith('/api/schedules') && init?.method === 'POST');
    expect(JSON.parse(String(post?.[1]?.body))).toMatchObject({ settings: { enabled } });
  });

  it('marks an invalid cron and prevents submission until the preview succeeds', async () => {
    const user = userEvent.setup();
    const normal = vi.mocked(fetch).getMockImplementation()!;
    vi.mocked(fetch).mockImplementation(async (input, init) => {
      if (String(input).endsWith('/api/schedules/preview') && JSON.parse(String(init?.body)).schedule.expression === 'not a cron') {
        return json({ error: 'Use five fields: minute, hour, day of month, month and day of week.', code: 'invalid_schedule' }, 422);
      }
      return normal(input, init);
    });
    render(NewSchedulePage);
    await user.type(await screen.findByLabelText('Name'), 'Review');
    await user.type(screen.getByLabelText('Prompt'), 'Work');
    await user.click(screen.getByRole('button', { name: 'Cron' }));
    const cron = screen.getByLabelText('Cron expression');
    const submit = screen.getByRole('button', { name: 'Create schedule' });
    await fireEvent.input(cron, { target: { value: 'not a cron' } });
    expect(submit).toBeDisabled();
    await fireEvent.change(cron);
    const error = await screen.findByText(/Use five fields/);
    expect(error).toBeVisible();
    expect(error).toHaveClass('text-bad');
    expect(cron).toHaveAttribute('aria-invalid', 'true');
    expect(cron).toHaveAccessibleDescription(error.textContent!);
    expect(submit).toBeDisabled();
    await fireEvent.input(cron, { target: { value: '0 9 * * *' } });
    await fireEvent.change(cron);
    await waitFor(() => expect(submit).toBeEnabled());
    expect(cron).not.toHaveAttribute('aria-invalid');
  });

  it('blocks another save after the server identifies an invalid prompt', async () => {
    const user = userEvent.setup();
    const normal = vi.mocked(fetch).getMockImplementation()!;
    vi.mocked(fetch).mockImplementation(async (input, init) => {
      if (String(input).endsWith('/api/schedules') && init?.method === 'POST') {
        return json({ error: 'Invalid timeout.', code: 'invalid_prompt', fields: { prompt: 'Invalid timeout.' } }, 422);
      }
      return normal(input, init);
    });
    render(NewSchedulePage);
    await user.type(await screen.findByLabelText('Name'), 'Review');
    const prompt = screen.getByLabelText('Prompt');
    await user.type(prompt, 'Work');
    const submit = screen.getByRole('button', { name: 'Create schedule' });
    await user.click(submit);
    await screen.findByText('Invalid timeout.');
    expect(prompt).toHaveAttribute('aria-invalid', 'true');
    expect(submit).toBeDisabled();
    await user.type(prompt, ' corrected');
    expect(submit).toBeEnabled();
  });
});
