import { fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import EditSchedulePage from './EditSchedulePage.svelte';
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

  it('keeps a schedule with damaged settings off until its settings are read', async () => {
    const user = userEvent.setup();
    location.hash = '#schedules/review/edit';
    const normal = vi.mocked(fetch).getMockImplementation()!;
    vi.mocked(fetch).mockImplementation(async (input, init) => {
      if (String(input).endsWith('/api/schedules/review') && !init?.method) {
        return Response.json({ id: 'review', prompt: 'Work', raw_settings: '{"enabled": false,' }, { headers: { ETag: '"1"' } });
      }
      return normal(input, init);
    });
    render(EditSchedulePage);
    await user.type(await screen.findByLabelText('Name'), 'Review');
    expect(screen.getByRole('switch', { name: 'Enabled' })).toHaveAttribute('aria-checked', 'false');
    await user.click(screen.getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(vi.mocked(fetch).mock.calls.some(([, init]) => init?.method === 'PUT')).toBe(true));
    const put = vi.mocked(fetch).mock.calls.find(([, init]) => init?.method === 'PUT');
    expect(JSON.parse(String(put?.[1]?.body))).toMatchObject({ settings: { enabled: false } });
  });

  it('checks the options of the prompt while it is typed', async () => {
    const user = userEvent.setup();
    render(NewSchedulePage);
    await user.type(await screen.findByLabelText('Name'), 'Review');
    const prompt = screen.getByLabelText('Prompt');
    const submit = screen.getByRole('button', { name: 'Create schedule' });
    await fireEvent.input(prompt, { target: { value: '---\ntimeout: abc\n---\nWork' } });
    const error = screen.getByText('Timeout must be a positive duration, such as 25m or 1h15m.');
    expect(error).toHaveClass('text-bad');
    expect(prompt).toHaveAttribute('aria-invalid', 'true');
    expect(prompt).toHaveAccessibleDescription(expect.stringContaining(error.textContent!));
    expect(submit).toBeDisabled();
    await fireEvent.input(prompt, { target: { value: '---\ntimeout: abc\n---\nWork more' } });
    expect(submit).toBeDisabled();
    await fireEvent.input(prompt, { target: { value: '---\ntimeout: 25m\nmax_retries: -5\n---\nWork' } });
    expect(screen.getByText('Max retries must be zero or a positive whole number.')).toBeVisible();
    await fireEvent.input(prompt, { target: { value: '---\ntimeout: 25m\nmax_retries: 2\n---\nWork' } });
    await waitFor(() => expect(submit).toBeEnabled());
    expect(prompt).not.toHaveAttribute('aria-invalid');
  });

  it('keeps the timing error while the next text is typed, and asks once typing stops', async () => {
    const normal = vi.mocked(fetch).getMockImplementation()!;
    vi.mocked(fetch).mockImplementation(async (input, init) => {
      if (String(input).endsWith('/api/schedules/preview') && !/^\d/.test(JSON.parse(String(init?.body)).schedule.expression ?? '0')) {
        return json({ error: 'Use five fields: minute, hour, day of month, month and day of week.', code: 'invalid_schedule' }, 422);
      }
      return normal(input, init);
    });
    const previews = () => vi.mocked(fetch).mock.calls.filter(([url]) => String(url).endsWith('/api/schedules/preview')).length;
    render(NewSchedulePage);
    await userEvent.setup().click(await screen.findByRole('button', { name: 'Cron' }));
    const cron = screen.getByLabelText('Cron expression');
    await fireEvent.input(cron, { target: { value: 'not a cron' } });
    const error = await screen.findByText(/Use five fields/);
    const before = previews();
    for (const value of ['not a cro', 'not a cr', 'not a c']) {
      await fireEvent.input(cron, { target: { value } });
      expect(error).toBeInTheDocument();
      expect(cron).toHaveAttribute('aria-invalid', 'true');
    }
    expect(screen.getByRole('button', { name: 'Create schedule' })).toBeDisabled();
    await waitFor(() => expect(previews()).toBe(before + 1));
    await new Promise((resolve) => setTimeout(resolve, 350));
    expect(previews()).toBe(before + 1);
    expect(error).toBeInTheDocument();
    await fireEvent.input(cron, { target: { value: '0 9 * * *' } });
    await waitFor(() => expect(error).not.toBeInTheDocument());
  });

  it('does not call the timing wrong when the preview fails for another reason', async () => {
    const user = userEvent.setup();
    const normal = vi.mocked(fetch).getMockImplementation()!;
    vi.mocked(fetch).mockImplementation(async (input, init) => {
      if (String(input).endsWith('/api/schedules/preview')) return json({ error: 'Another preview is running.', code: 'preview_busy' }, 429);
      return normal(input, init);
    });
    render(NewSchedulePage);
    await user.type(await screen.findByLabelText('Name'), 'Review');
    await user.type(screen.getByLabelText('Prompt'), 'Work');
    expect(await screen.findByText(/The next dates could not be shown/)).toHaveAttribute('role', 'status');
    expect(screen.getByLabelText('At')).not.toHaveAttribute('aria-invalid');
    expect(screen.getByRole('button', { name: 'Create schedule' })).toBeEnabled();
  });

  it('marks the days, not the time, when no weekday is chosen', async () => {
    const user = userEvent.setup();
    const normal = vi.mocked(fetch).getMockImplementation()!;
    vi.mocked(fetch).mockImplementation(async (input, init) => {
      if (String(input).endsWith('/api/schedules/preview') && JSON.parse(String(init?.body)).schedule.days?.length === 0) {
        return json({ error: 'Choose at least one weekday.', code: 'invalid_schedule' }, 422);
      }
      return normal(input, init);
    });
    render(NewSchedulePage);
    await user.click(await screen.findByRole('button', { name: 'Weekly' }));
    await user.click(screen.getByRole('button', { name: 'Monday' }));
    const error = await screen.findByText('Choose at least one weekday.');
    const days = screen.getByRole('group', { name: 'Days' });
    expect(days).toHaveAttribute('data-key', 'schedule-rule.days');
    expect(days.closest('fieldset')!.querySelector('legend')).toHaveTextContent('On');
    expect(days).toHaveAttribute('aria-invalid', 'true');
    expect(days).toHaveAccessibleDescription(error.textContent!);
    expect(screen.getByLabelText('At')).not.toHaveAttribute('aria-invalid');
  });

  it('says beside the button what is still missing', async () => {
    const user = userEvent.setup();
    render(NewSchedulePage);
    const name = await screen.findByLabelText('Name');
    const submit = screen.getByRole('button', { name: 'Create schedule' });
    expect(submit).toBeDisabled();
    expect(submit).toHaveAccessibleDescription('Enter a name.');
    await user.type(name, '!!!');
    expect(submit).toHaveAccessibleDescription('Enter a folder ID.');
    await user.type(name, 'Review');
    expect(submit).toHaveAccessibleDescription('Enter a prompt.');
    await user.type(screen.getByLabelText('Prompt'), 'Work');
    await waitFor(() => expect(submit).toBeEnabled());
    expect(submit).not.toHaveAccessibleDescription();
  });

  it('keeps the folder ID under Advanced and opens it only when the name gives none', async () => {
    const user = userEvent.setup();
    const view = render(NewSchedulePage);
    const name = await screen.findByLabelText('Name');
    const advanced = screen.getByLabelText('Folder ID').closest('details')!;
    expect(advanced).not.toHaveAttribute('open');
    expect(view.container).not.toHaveTextContent('scheduled/');
    await user.type(name, 'Monday review');
    expect(screen.getByLabelText('Folder ID')).toHaveValue('monday-review');
    expect(advanced).not.toHaveAttribute('open');
    await user.clear(name);
    await user.type(name, '!!!');
    expect(advanced).toHaveAttribute('open');
    // A valid ID typed into the open section does not close it around the field.
    await user.type(screen.getByLabelText('Folder ID'), 'ok');
    expect(screen.getByLabelText('Folder ID')).toHaveValue('ok');
    expect(advanced).toHaveAttribute('open');
  });

  it('goes back on Esc, and its first control is called Back', async () => {
    location.hash = '#schedules/new';
    render(NewSchedulePage);
    await screen.findByLabelText('Name');
    expect(screen.getByRole('link', { name: 'Back' })).toHaveAttribute('href', '#schedules');
    const zones = document.querySelector<HTMLDetailsElement>('[data-tz]')!;
    zones.open = true;
    await fireEvent(zones, new Event('toggle'));
    fireEvent.keyDown(window, { key: 'Escape' });
    expect(location.hash).toBe('#schedules/new');
    await waitFor(() => expect(zones.open).toBe(false));
    fireEvent.keyDown(window, { key: 'Escape' });
    expect(location.hash).toBe('#schedules');
  });

  it('uses up the Escape that leaves, so nothing around the page leaves as well', async () => {
    location.hash = '#schedules/new';
    render(NewSchedulePage);
    await screen.findByRole('button', { name: 'Interval' });
    expect(await fireEvent.keyDown(window, { key: 'Escape' })).toBe(false);
    expect(location.hash).toBe('#schedules');
  });

  it('asks for the first run of an interval as a date and time in the zone, and names the script field', async () => {
    const user = userEvent.setup();
    render(NewSchedulePage);
    await user.click(await screen.findByRole('button', { name: 'Interval' }));
    const first = screen.getByLabelText('First run');
    expect(first).toHaveAttribute('type', 'datetime-local');
    expect((first as HTMLInputElement).value).toMatch(/T\d\d:\d\d$/);
    expect(first.parentElement!.querySelector('[data-tz]')).not.toBeNull();
    await waitFor(() => {
      const bodies = vi.mocked(fetch).mock.calls.filter(([url]) => String(url).endsWith('/api/schedules/preview')).map(([, init]) => JSON.parse(String(init?.body)));
      expect(bodies.at(-1).schedule.anchor).toMatch(/:00Z$/);
    });
    fireEvent.input(first, { target: { value: '' } });
    expect(await screen.findByRole('alert')).toHaveTextContent('Pick the first run.');
    await user.selectOptions(screen.getByLabelText('Unit'), 'd');
    expect(screen.getByRole('alert')).toHaveTextContent('Pick the first run.');
    expect(first).toHaveValue('');
    fireEvent.input(first, { target: { value: '2027-01-02T09:30' } });
    await waitFor(() => {
      const bodies = vi.mocked(fetch).mock.calls.filter(([url]) => String(url).endsWith('/api/schedules/preview')).map(([, init]) => JSON.parse(String(init?.body)));
      expect(bodies.at(-1).schedule).toMatchObject({ type: 'interval', anchor: '2027-01-02T09:30:00Z' });
    });
    await user.click(screen.getByRole('button', { name: 'Script' }));
    expect(screen.getByRole('textbox', { name: 'Script (JavaScript)' })).toBeVisible();
    expect(screen.queryByText('next.js')).toBeNull();
  });

  it('takes the old dates away as soon as the rule is typed over', async () => {
    const user = userEvent.setup();
    const normal = vi.mocked(fetch).getMockImplementation()!;
    vi.mocked(fetch).mockImplementation(async (input, init) => String(input).endsWith('/api/schedules/preview')
      ? json({ occurrences: [{ at: '2027-01-04T09:00:00Z' }], warnings: [] }) : normal(input, init));
    const view = render(NewSchedulePage);
    await user.click(await screen.findByRole('button', { name: 'Cron' }));
    const dates = () => view.container.querySelectorAll('[aria-labelledby="next-dates"] li');
    await waitFor(() => expect(dates()).toHaveLength(1));
    await fireEvent.input(screen.getByLabelText('Cron expression'), { target: { value: '0 10 * * *' } });
    expect(dates()).toHaveLength(0);
    expect(screen.getByText('Working out the dates…')).toBeVisible();
    await waitFor(() => expect(dates()).toHaveLength(1));
  });
});
