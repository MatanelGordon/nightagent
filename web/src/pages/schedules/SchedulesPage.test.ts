import { fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { tick } from 'svelte';
import { get } from 'svelte/store';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { nightly, relative } from '../../lib/format';
import { dismiss, notices } from '../../lib/notices';
import EditSchedulePage from './EditSchedulePage.svelte';
import NewSchedulePage from './NewSchedulePage.svelte';
import SchedulePage from './SchedulePage.svelte';
import SchedulesPage from './SchedulesPage.svelte';

const capabilities = { enabled: true, scripts_enabled: true, service_timezone: 'UTC', default_time: '09:00', scan_issues: [] };
const schedule = { id: 'build-check', name: 'Build check', revision: 'one', enabled: true, timezone: 'Asia/Tokyo', type: 'weekly', summary: 'Mon at 11:00', state: 'scheduled', next_at: '2026-12-28T02:00:00Z', last_run: null, issue: null };
const definition = { id: 'build-check', prompt: '# Build', settings: { version: 1, name: 'Build check', enabled: true, timezone: 'Asia/Tokyo', schedule: { type: 'weekly', days: ['Monday'], at: '11:00' } } };

function json(body: unknown, status = 200, headers: Record<string, string> = {}) {
  return new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json', ...headers } });
}

// openAt sets the address and waits for its event, which the leave guard would otherwise take for a way out.
async function openAt(hash: string) {
  if (location.hash === hash) return;
  const arrived = new Promise((done) => window.addEventListener('hashchange', done, { once: true }));
  location.hash = hash;
  await arrived;
}

describe('schedule pages', () => {
  beforeEach(() => {
    vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      if (url.includes('/api/schedules?')) return json({ capabilities, items: [schedule], next_cursor: '' });
      if (url.endsWith('/api/schedules/build-check/status')) return json(schedule);
      if (url.endsWith('/api/schedules/build-check/runs')) return json({ items: [], next_cursor: '' });
      if (url.endsWith('/api/schedules/build-check') && (!init?.method || init.method === 'GET')) return json(definition, 200, { ETag: '"one"' });
      if (url.endsWith('/api/schedules/preview')) return json({ occurrences: ['2026-12-28T02:00:00Z', '2026-12-29T02:00:00Z', '2026-12-30T02:00:00Z', '2026-12-31T02:00:00Z', '2027-01-01T02:00:00Z'].map((at) => ({ at })), warnings: [] });
      return json({}, init?.method === 'POST' ? 201 : 200);
    }));
  });
  afterEach(() => {
    for (const notice of get(notices)) dismiss(notice.id);
    vi.useRealTimers();
    vi.unstubAllGlobals();
  });

  it('lists real schedules, inline problems, and enabled switches', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    vi.setSystemTime(new Date('2026-12-24T02:00:00Z'));
    location.hash = '#schedules';
    render(SchedulesPage);
    expect(screen.getByRole('status')).toHaveTextContent('Loading schedules');
    expect(await screen.findAllByRole('link', { name: /Build check/ })).toHaveLength(2);
    expect(screen.getAllByText(relative(schedule.next_at, Date.now()))).toHaveLength(2);
    expect(screen.getAllByText(nightly(schedule.next_at, { timeZone: schedule.timezone }))).toHaveLength(2);
    const toggle = screen.getAllByRole('switch', { name: 'Build check enabled' })[0];
    expect(toggle).toHaveAttribute('aria-checked', 'true');
    await userEvent.setup().click(toggle);
    expect(screen.getByRole('alertdialog', { name: 'Disable schedule' })).toBeVisible();
  });

  it('leaves the New schedule button to the top bar and keeps the count on its own', async () => {
    render(SchedulesPage);
    const count = await screen.findByText(/\d+ of \d+ enabled/);
    expect(screen.queryByRole('link', { name: 'New schedule' })).toBeNull();
    expect(count.parentElement).toBe(screen.getByRole('search', { name: 'Filter schedules' }).parentElement);
  });

  it('shows the name of a schedule as a link on the phone card as in the table', async () => {
    location.hash = '#schedules';
    render(SchedulesPage);
    const card = (await screen.findByRole('list', { name: 'Schedules' })).querySelector('li')!;
    const name = within(card).getByText(schedule.name);
    expect(name).toHaveClass('link');
    expect(within(card).getByText(schedule.id)).not.toHaveClass('link');
  });

  it('filters with the shared search field, state chips and a select that ask the server again', async () => {
    render(SchedulesPage);
    const filters = await screen.findByRole('search', { name: 'Filter schedules' });
    const search = within(filters).getByRole('searchbox', { name: 'Search by name or ID' });
    expect(search.parentElement?.querySelector('use')).toHaveAttribute('href', '#i-search');
    const type = within(filters).getByRole('combobox', { name: 'Rule type' });
    expect(type).toHaveClass('input', 'tab:w-auto');
    const state = within(filters).getByRole('group', { name: 'State' });
    expect(within(state).getAllByRole('button').map(chip => chip.textContent)).toEqual(['All', 'Problems', 'Waiting', 'Scheduled', 'Disabled']);
    expect(within(state).getByRole('button', { name: 'All' })).toHaveAttribute('aria-pressed', 'true');
    for (const chip of within(state).getAllByRole('button')) expect(chip).toHaveClass('chip');
    const user = userEvent.setup();
    await user.type(search, 'build');
    await user.click(within(state).getByRole('button', { name: 'Problems' }));
    expect(within(state).getByRole('button', { name: 'Problems' })).toHaveAttribute('aria-pressed', 'true');
    await user.selectOptions(type, 'weekly');
    await waitFor(() => expect(vi.mocked(fetch).mock.calls.map(([url]) => String(url)).at(-1)).toContain('schedules?q=build&state=problem&type=weekly'));
  });

  it('keeps the filters while a search that found nothing is emptied', async () => {
    render(SchedulesPage);
    const search = await screen.findByRole('searchbox', { name: 'Search by name or ID' });
    vi.mocked(fetch).mockResolvedValue(json({ capabilities, items: [], next_cursor: '' }));
    const user = userEvent.setup();
    await user.type(search, 'zzz');
    fireEvent.change(search);
    expect(await screen.findByText('No schedule matches')).toBeVisible();
    await user.clear(search);
    expect(screen.getByRole('search', { name: 'Filter schedules' })).toBeVisible();
    expect(screen.queryByText('No schedules yet')).toBeNull();
  });

  describe('when no schedule can start now', () => {
    const issue = { code: 'folder_moved', error: 'The folder of the schedules is not the one that NightAgent opened at its start. Restart NightAgent.' };

    it('shows the reason above the list', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(json({ capabilities: { ...capabilities, issue }, items: [schedule], next_cursor: '' }));
      render(SchedulesPage);
      expect(await screen.findAllByRole('link', { name: /Build check/ })).toHaveLength(2);
      const notice = screen.getByRole('alert');
      expect(notice).toHaveTextContent(issue.error);
      expect(notice.compareDocumentPosition(screen.getByRole('list', { name: 'Schedules' })) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    });

    it('shows the reason instead of "No schedules yet" and still offers New schedule', async () => {
      vi.mocked(fetch).mockResolvedValueOnce(json({ capabilities: { ...capabilities, issue }, items: [], next_cursor: '' }));
      render(SchedulesPage);
      expect(await screen.findByRole('alert')).toHaveTextContent(issue.error);
      expect(screen.queryByText('No schedules yet')).toBeNull();
      expect(screen.getByRole('link', { name: 'New schedule' })).toHaveAttribute('href', '#schedules/new');
    });

    it('keeps the reason when a filter matches nothing', async () => {
      render(SchedulesPage);
      const search = await screen.findByRole('searchbox', { name: 'Search by name or ID' });
      vi.mocked(fetch).mockResolvedValue(json({ capabilities: { ...capabilities, issue }, items: [], next_cursor: '' }));
      await userEvent.setup().type(search, 'zzz');
      fireEvent.change(search);
      expect(await screen.findByText('No schedule matches')).toBeVisible();
      expect(screen.getByRole('alert')).toHaveTextContent(issue.error);
    });

    it('shows no notice without a reason', async () => {
      render(SchedulesPage);
      await screen.findAllByRole('link', { name: /Build check/ });
      expect(screen.queryByRole('alert')).toBeNull();
    });
  });

  it('renders an empty state and an error state', async () => {
    vi.mocked(fetch).mockResolvedValueOnce(json({ capabilities, items: [], next_cursor: '' }));
    const view = render(SchedulesPage);
    expect(await screen.findByText('No schedules yet')).toBeVisible();
    const invitation = screen.getByRole('link', { name: 'New schedule' });
    expect(invitation).toHaveAttribute('href', '#schedules/new');
    // The top bar has the primary one.
    expect(invitation).toHaveClass('btn', 'mt-4');
    expect(invitation).not.toHaveClass('btn-primary');
    expect(screen.queryByRole('search')).toBeNull();
    expect(screen.queryByText(/of 0/)).toBeNull();
    view.unmount();
    vi.mocked(fetch).mockRejectedValueOnce(new Error('offline'));
    render(SchedulesPage);
    expect(await screen.findByRole('alert')).toHaveTextContent('offline');
  });

  it('shows an em dash for disabled schedules without a next date', async () => {
    const disabled = { ...schedule, enabled: false, state: 'disabled', next_at: '' };
    vi.mocked(fetch).mockImplementation(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      if (url.includes('/api/schedules?')) return json({ capabilities, items: [disabled], next_cursor: '' });
      if (url.endsWith('/api/schedules/build-check/status')) return json(disabled);
      if (url.endsWith('/api/schedules/build-check/runs')) return json({ items: [], next_cursor: '' });
      if (url.endsWith('/api/schedules/build-check') && (!init?.method || init.method === 'GET')) return json({ ...definition, settings: { ...definition.settings, enabled: false } }, 200, { ETag: '"one"' });
      return json({});
    });
    const list = render(SchedulesPage);
    const listLinks = await screen.findAllByRole('link', { name: /Build check/ });
    const mobileRow = listLinks[0].closest('li')!;
    const tableRow = listLinks[1].closest('tr')!;
    expect(mobileRow).toHaveTextContent('—');
    expect(tableRow.querySelector('td:nth-child(3) .font-mono')).toHaveTextContent('—');
    list.unmount();

    location.hash = '#schedules/build-check';
    render(SchedulePage);
    const nextDue = await screen.findByText('Next due');
    expect(nextDue.nextElementSibling).toHaveTextContent('—');
  });

  it('separates every link in schedule history', async () => {
    const original = vi.mocked(fetch).getMockImplementation()!;
    vi.mocked(fetch).mockImplementation((input: RequestInfo | URL, init?: RequestInit) => {
      if (String(input).endsWith('/api/schedules/build-check/runs')) return Promise.resolve(json({ items: [{
        id: 'run-1', step: 'prompt.md', status: 'done', started: '2026-12-22T02:00:00Z', scheduled_for: '2026-12-22T02:00:00Z',
        revision: 'one', timezone: 'Asia/Tokyo', summary: 'Tue at 11:00', finished: '2026-12-22T02:01:00Z', attempts: 1, report: 'ready'
      }] }));
      return original(input, init);
    });
    location.hash = '#schedules/build-check';
    render(SchedulePage);

    const report = await screen.findByRole('link', { name: 'Report' });
    expect(report.closest('td')?.textContent).toBe('Run · Output log · Report');
    expect(report.closest('td')?.querySelectorAll('a')[1].getAttribute('href')).toMatch(/^#step\/.+\/log$/);
  });

  it('creates a schedule with accessible rule controls and a five-date preview', async () => {
    location.hash = '#schedules/new';
    render(NewSchedulePage);
    expect(await screen.findByRole('heading', { name: 'New schedule' })).toBeVisible();
    await userEvent.setup().type(await screen.findByRole('textbox', { name: 'Name' }), 'Monday review');
    expect(screen.getByRole('textbox', { name: 'Folder ID' })).toHaveValue('monday-review');
    expect(await screen.findAllByRole('listitem')).toHaveLength(5);
    await fireEvent(window, new Event('beforeunload', { cancelable: true }));
  });

  it('leaves the width of the time field to the browser, whose clock can have 12 or 24 hours', async () => {
    location.hash = '#schedules/new';
    render(NewSchedulePage);

    const at = await screen.findByLabelText('At');
    expect(at).toHaveClass('w-auto', 'flex-none');
    expect(at.className).not.toMatch(/\bw-\[/);
  });

  it('opens the time zone panel inside the editor, from the left edge of the row', async () => {
    location.hash = '#schedules/new';
    render(NewSchedulePage);

    const row = (await screen.findByLabelText('At')).parentElement!;
    expect(row).toHaveClass('relative', '[&_[data-tz]]:static', '[&_[data-tz]>div]:left-0', '[&_[data-tz]>div]:right-auto');
  });

  it('requires a name and prompt before creating a schedule', async () => {
    const user = userEvent.setup();
    location.hash = '#schedules/new';
    render(NewSchedulePage);

    const name = await screen.findByRole('textbox', { name: 'Name' });
    const submit = screen.getByRole('button', { name: 'Create schedule' });
    expect(submit).toBeDisabled();
    await user.click(name);
    await user.tab();
    expect(name).toHaveAttribute('aria-invalid', 'true');
    await user.type(name, 'Review');
    expect(name).not.toHaveAttribute('aria-invalid');
    expect(submit).toBeDisabled();
    await user.type(screen.getByLabelText('Prompt'), 'Work');
    expect(submit).toBeEnabled();
  });

  it('shows preview dates in the schedule time zone', async () => {
    location.hash = '#schedules/build-check/edit';
    render(EditSchedulePage);

    expect(await screen.findByText(nightly(schedule.next_at, { timeZone: schedule.timezone }))).toBeVisible();
    expect(screen.queryByText(nightly(schedule.next_at))).toBeNull();
  });

  it('ignores a preview response that arrives after a newer one', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    let releaseOld!: (response: Response) => void;
    let releaseNew!: (response: Response) => void;
    let signalOldStarted!: () => void;
    let signalNewStarted!: () => void;
    const oldStarted = new Promise<void>((resolve) => { signalOldStarted = resolve; });
    const newStarted = new Promise<void>((resolve) => { signalNewStarted = resolve; });
    const oldResponse = new Promise<Response>((resolve) => { releaseOld = resolve; });
    const newResponse = new Promise<Response>((resolve) => { releaseNew = resolve; });
    const normal = vi.mocked(fetch).getMockImplementation()!;
    let previews = 0;
    vi.mocked(fetch).mockImplementation(async (input: RequestInfo | URL, init?: RequestInit) => {
      if (!String(input).endsWith('/api/schedules/preview')) return normal(input, init);
      previews += 1;
      if (previews === 2) { signalOldStarted(); return oldResponse; }
      if (previews === 3) { signalNewStarted(); return newResponse; }
      return json({ occurrences: [], warnings: [] });
    });
    location.hash = '#schedules/build-check/edit';
    render(EditSchedulePage);
    const at = await screen.findByLabelText('At');
    await fireEvent.change(at, { target: { value: '10:00' } });
    await oldStarted;
    await fireEvent.change(at, { target: { value: '11:00' } });
    await newStarted;
    releaseNew(json({ occurrences: [], warnings: [{ message: 'new preview' }] }));
    expect(await screen.findByText('new preview')).toBeVisible();

    releaseOld(json({ occurrences: [], warnings: [{ message: 'old preview' }] }));
    let signalTurn!: () => void;
    const nextTurn = new Promise<void>((resolve) => { signalTurn = resolve; });
    setTimeout(signalTurn, 0);
    await vi.advanceTimersByTimeAsync(0);
    await nextTurn;
    await tick();
    expect(screen.getByText('new preview')).toBeVisible();
    expect(screen.queryByText('old preview')).toBeNull();
  });

  it('edits with If-Match and shows a conflict without losing the draft', async () => {
    location.hash = '#schedules/build-check/edit';
    render(EditSchedulePage);
    const name = await screen.findByRole('textbox', { name: 'Name' });
    await userEvent.setup().clear(name);
    await userEvent.setup().type(name, 'Team check');
    vi.mocked(fetch).mockResolvedValueOnce(json({ error: 'changed', code: 'revision_changed' }, 409));
    await userEvent.setup().click(screen.getByRole('button', { name: 'Save' }));
    expect(await screen.findByRole('alert')).toHaveTextContent(/changed/);
    expect(name).toHaveValue('Team check');
  });

  it('keeps edits typed while a schedule save is pending', async () => {
    const user = userEvent.setup();
    let releasePut!: (response: Response) => void;
    let signalPutStarted!: () => void;
    const putStarted = new Promise<void>((resolve) => { signalPutStarted = resolve; });
    const putResponse = new Promise<Response>((resolve) => { releasePut = resolve; });
    const normal = vi.mocked(fetch).getMockImplementation()!;
    vi.mocked(fetch).mockImplementation(async (input: RequestInfo | URL, init?: RequestInit) => {
      if (String(input).endsWith('/api/schedules/build-check') && init?.method === 'PUT') {
        signalPutStarted();
        return putResponse;
      }
      return normal(input, init);
    });
    // The address is there before the page, as in a browser: its event must not reach the draft.
    await openAt('#schedules/build-check/edit');
    render(EditSchedulePage);
    const name = await screen.findByRole('textbox', { name: 'Name' });
    await user.clear(name);
    await user.type(name, 'Submitted name');
    await user.click(screen.getByRole('button', { name: 'Save' }));
    await putStarted;
    await user.type(name, ' later');
    releasePut(json({}));
    await waitFor(() => expect(screen.getByRole('button', { name: 'Save' })).toBeEnabled());

    const put = vi.mocked(fetch).mock.calls.find(([url, init]) => String(url).endsWith('/api/schedules/build-check') && init?.method === 'PUT');
    expect(JSON.parse(String(put?.[1]?.body))).toMatchObject({ settings: { name: 'Submitted name' } });
    expect(name).toHaveValue('Submitted name later');
    expect(location.hash).toBe('#schedules/build-check/edit');
    await user.click(screen.getByRole('link', { name: 'Cancel' }));
    expect(await screen.findByRole('alertdialog', { name: 'Discard unsaved schedule changes?' })).toBeVisible();
    expect(location.hash).toBe('#schedules/build-check/edit');
  });

  it('keeps a refused schedule save as a notice after leaving the editor', async () => {
    const user = userEvent.setup();
    let releasePut!: (response: Response) => void;
    let signalPutStarted!: () => void;
    const putStarted = new Promise<void>((resolve) => { signalPutStarted = resolve; });
    const putResponse = new Promise<Response>((resolve) => { releasePut = resolve; });
    const normal = vi.mocked(fetch).getMockImplementation()!;
    vi.mocked(fetch).mockImplementation(async (input: RequestInfo | URL, init?: RequestInit) => {
      if (String(input).endsWith('/api/schedules/build-check') && init?.method === 'PUT') {
        signalPutStarted();
        return putResponse;
      }
      return normal(input, init);
    });
    location.hash = '#schedules/build-check/edit';
    const view = render(EditSchedulePage);
    const name = await screen.findByRole('textbox', { name: 'Name' });
    await user.clear(name);
    await user.type(name, 'Submitted name');
    await user.click(screen.getByRole('button', { name: 'Save' }));
    await putStarted;

    view.unmount();
    releasePut(json({ error: 'The schedule could not be saved.' }, 500));

    await waitFor(() => expect(get(notices).find(({ key }) => key === 'action:schedule-save:build-check')).toMatchObject({
      tone: 'error', text: 'The schedule could not be saved.'
    }));
    expect(location.hash).toBe('#schedules/build-check/edit');
  });

  it('merges concurrent enabled and script changes before retrying a save', async () => {
    const user = userEvent.setup();
    const first = {
      id: 'build-check', prompt: '# Build', script: 'console.log("first")',
      settings: { version: 1, name: 'Build check', enabled: true, timezone: 'UTC', schedule: { type: 'script' } }
    };
    const concurrent = {
      ...first, script: 'console.log("concurrent")',
      settings: { ...first.settings, enabled: false }
    };
    let reads = 0;
    let writes = 0;
    vi.mocked(fetch).mockImplementation(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      if (url.includes('/api/schedules?')) return json({ capabilities, items: [schedule], next_cursor: '' });
      if (url.endsWith('/api/schedules/build-check') && (!init?.method || init.method === 'GET')) {
        reads++;
        return json(reads === 1 ? first : concurrent, 200, { ETag: reads === 1 ? '"one"' : '"two"' });
      }
      if (url.endsWith('/api/schedules/build-check') && init?.method === 'PUT' && ++writes === 1) {
        return json({ error: 'changed', code: 'revision_changed' }, 412);
      }
      return json({});
    });
    location.hash = '#schedules/build-check/edit';
    render(EditSchedulePage);
    const name = await screen.findByRole('textbox', { name: 'Name' });
    await user.clear(name);
    await user.type(name, 'My build check');
    await user.click(screen.getByRole('button', { name: 'Save' }));

    const enabledConflict = await screen.findByRole('group', { name: 'Enabled' });
    const scriptConflict = screen.getByRole('group', { name: 'Script' });
    await user.click(within(enabledConflict).getByRole('radio', { name: 'Saved version' }));
    await user.click(within(scriptConflict).getByRole('radio', { name: 'Saved version' }));
    await user.click(screen.getByRole('button', { name: 'Apply selected changes' }));
    expect(screen.getByRole('switch', { name: 'Enabled' })).toHaveAttribute('aria-checked', 'false');
    expect(screen.getByRole('textbox', { name: 'Script (JavaScript)' })).toHaveValue('console.log("concurrent")');

    await user.click(screen.getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(writes).toBe(2));
    const puts = vi.mocked(fetch).mock.calls.filter(([url, init]) => String(url).endsWith('/api/schedules/build-check') && init?.method === 'PUT');
    expect(JSON.parse(String(puts[1][1]?.body))).toMatchObject({
      script: 'console.log("concurrent")',
      settings: { name: 'My build check', enabled: false, schedule: { type: 'script' } }
    });
  });

  it('confirms removal after adopting a script from a conflict', async () => {
    const user = userEvent.setup();
    const concurrent = {
      ...definition,
      script: 'console.log("concurrent")',
      settings: { ...definition.settings, schedule: { type: 'script' } }
    };
    let reads = 0;
    let writes = 0;
    vi.mocked(fetch).mockImplementation(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      if (url.includes('/api/schedules?')) return json({ capabilities, items: [schedule], next_cursor: '' });
      if (url.endsWith('/api/schedules/build-check') && (!init?.method || init.method === 'GET')) {
        reads += 1;
        return json(reads === 1 ? definition : concurrent, 200, { ETag: reads === 1 ? '"one"' : '"two"' });
      }
      if (url.endsWith('/api/schedules/build-check') && init?.method === 'PUT' && ++writes === 1) {
        return json({ error: 'changed', code: 'revision_changed' }, 412);
      }
      if (url.endsWith('/api/schedules/preview')) return json({ occurrences: [], warnings: [] });
      return json({});
    });
    await openAt('#schedules/build-check/edit');
    render(EditSchedulePage);
    const name = await screen.findByRole('textbox', { name: 'Name' });
    await user.type(name, ' changed');
    await user.click(screen.getByRole('button', { name: 'Save' }));
    await user.click(within(await screen.findByRole('group', { name: 'Timing' })).getByRole('radio', { name: 'Saved version' }));
    await user.click(within(screen.getByRole('group', { name: 'Script' })).getByRole('radio', { name: 'Saved version' }));
    await user.click(screen.getByRole('button', { name: 'Apply selected changes' }));
    expect(screen.getByRole('textbox', { name: 'Script (JavaScript)' })).toHaveValue('console.log("concurrent")');

    await user.click(screen.getByRole('button', { name: 'Daily' }));
    await user.click(screen.getByRole('button', { name: 'Save' }));
    expect(screen.getByRole('alertdialog', { name: 'Remove the script?' })).toBeVisible();
    expect(writes).toBe(1);
  });

  it('confirms before changing a loaded script rule deletes next.js', async () => {
    const user = userEvent.setup();
    const scripted = {
      id: 'build-check', prompt: '# Build', script: 'console.log("next")',
      settings: { version: 1, name: 'Build check', enabled: true, timezone: 'UTC', schedule: { type: 'script' } }
    };
    vi.mocked(fetch).mockImplementation(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      if (url.includes('/api/schedules?')) return json({ capabilities, items: [schedule], next_cursor: '' });
      if (url.endsWith('/api/schedules/build-check') && (!init?.method || init.method === 'GET')) return json(scripted, 200, { ETag: '"one"' });
      if (url.endsWith('/api/schedules/preview')) return json({ occurrences: [], warnings: [] });
      return json({});
    });
    location.hash = '#schedules/build-check/edit';
    render(EditSchedulePage);
    await screen.findByRole('textbox', { name: 'Script (JavaScript)' });
    await user.click(screen.getByRole('button', { name: 'Daily' }));
    await user.click(screen.getByRole('button', { name: 'Save' }));

    expect(screen.getByRole('alertdialog', { name: 'Remove the script?' })).toBeVisible();
    expect(vi.mocked(fetch).mock.calls.some(([url, init]) => String(url).endsWith('/api/schedules/build-check') && init?.method === 'PUT')).toBe(false);
    await user.click(screen.getByRole('button', { name: 'Remove script and save' }));
    await waitFor(() => expect(fetch).toHaveBeenCalledWith(expect.stringContaining('/api/schedules/build-check'), expect.objectContaining({ method: 'PUT' })));
    const put = vi.mocked(fetch).mock.calls.find(([url, init]) => String(url).endsWith('/api/schedules/build-check') && init?.method === 'PUT');
    expect(JSON.parse(String(put?.[1]?.body))).toMatchObject({ settings: { schedule: { type: 'daily' } } });
    expect(JSON.parse(String(put?.[1]?.body))).not.toHaveProperty('script');
  });

  it('keeps a custom next.js while malformed settings are repaired', async () => {
    const user = userEvent.setup();
    const damaged = {
      id: 'build-check', prompt: '# Build', script: 'console.log("custom next")', raw_settings: '{"version":', issues: []
    };
    const normal = vi.mocked(fetch).getMockImplementation()!;
    vi.mocked(fetch).mockImplementation(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      if (url.endsWith('/api/schedules/build-check') && (!init?.method || init.method === 'GET')) {
        return json(damaged, 200, { ETag: '"one"' });
      }
      return normal(input, init);
    });
    location.hash = '#schedules/build-check/edit';
    render(EditSchedulePage);
    const raw = await screen.findByLabelText('settings.json as stored');
    await fireEvent.input(raw, { target: { value: JSON.stringify({ version: 1, name: 'Build check', enabled: true, timezone: 'UTC', schedule: { type: 'script' } }) } });
    await user.click(screen.getByRole('button', { name: 'Read into form' }));

    expect(screen.getByRole('textbox', { name: 'Script (JavaScript)' })).toHaveValue('console.log("custom next")');
  });

  it('shows schedule details and empty history', async () => {
    location.hash = '#schedules/build-check';
    render(SchedulePage);
    expect(await screen.findByRole('heading', { name: 'Build check' })).toBeVisible();
    expect(screen.getByText(nightly(schedule.next_at, { timeZone: schedule.timezone }))).toBeVisible();
    expect(screen.queryByText(nightly(schedule.next_at))).toBeNull();
    expect(screen.getAllByText('No runs yet')).toHaveLength(2);
  });

  it.each([
    ['editor', '#schedules/build-check/edit', () => render(EditSchedulePage), () => screen.findByRole('textbox', { name: 'Name' })],
    ['details', '#schedules/build-check', () => render(SchedulePage), () => screen.findByRole('heading', { name: 'Build check' })]
  ])('loads schedule %s directly when fuzzy search returns another item', async (_name, hash, renderPage, loaded) => {
    const normal = vi.mocked(fetch).getMockImplementation()!;
    vi.mocked(fetch).mockImplementation(async (input: RequestInfo | URL, init?: RequestInit) => {
      if (String(input).includes('/api/schedules?')) {
        return json({ capabilities, items: [{ ...schedule, id: 'build-monitor', name: 'Build monitor' }], next_cursor: '' });
      }
      return normal(input, init);
    });
    location.hash = hash;
    renderPage();

    expect(await loaded()).toBeVisible();
    expect(screen.queryByText('Schedule not found.')).toBeNull();
  });
});

describe('the When column', () => {
  const badCron = {
    ...schedule, id: 'bad-cron', name: 'Bad cron', type: 'cron', summary: 'Cron 0 25 * * *', state: 'invalid', next_at: '',
    schedule: { type: 'cron', expression: '0 25 * * *' }, issue: { error: 'The hour field "25" is invalid: use values from 0 to 23.' }
  };
  const kolkata = { ...schedule, id: 'far', name: 'Far', timezone: 'Asia/Kolkata', type: 'interval', summary: 'Every 6h', schedule: { type: 'interval', every: '6h', anchor: '2026-12-28T00:00:00Z' } };
  const daily = { ...schedule, id: 'nightly', name: 'Nightly', timezone: 'UTC', type: 'daily', summary: 'Daily at 23:00', schedule: { type: 'daily', at: '23:00' } };
  beforeEach(() => { vi.stubGlobal('fetch', vi.fn(async () => json({ capabilities, items: [schedule], next_cursor: '' }))); });
  afterEach(() => {
    for (const notice of get(notices)) dismiss(notice.id);
    vi.unstubAllGlobals();
  });
  const serve = (items: object[]) => vi.mocked(fetch).mockImplementation(async () => json({ capabilities, items, next_cursor: '' }));

  it('names the column When', async () => {
    render(SchedulesPage);
    await screen.findAllByRole('link', { name: /Build check/ });
    const heads = screen.getAllByRole('columnheader').map((head) => head.textContent);
    expect(heads).toContain('When');
    expect(heads).not.toContain('Rule');
  });

  it('describes the switch and the link of a schedule with a problem by its error, in the normal text colour', async () => {
    serve([badCron, daily]);
    render(SchedulesPage);
    const switches = await screen.findAllByRole('switch', { name: 'Bad cron enabled' });
    const links = screen.getAllByRole('link', { name: /Bad cron/ });
    expect(switches).toHaveLength(2);
    const ids = new Set<string>();
    for (const control of [...switches, ...links]) {
      const id = control.getAttribute('aria-describedby')!;
      ids.add(id);
      const error = document.getElementById(id)!;
      expect(error).toHaveTextContent('The hour field "25" is invalid: use values from 0 to 23.');
      expect(error).toHaveClass('text-fg');
      expect(error).not.toHaveClass('text-bad');
    }
    expect(ids.size).toBe(2);
    expect(document.querySelectorAll('[id^="schedule-error-"]')).toHaveLength(2);
    expect(screen.getAllByRole('switch', { name: 'Nightly enabled' })[0]).not.toHaveAttribute('aria-describedby');
  });

  it('shows the offset of a zone that is not the one of the service, and only then', async () => {
    serve([kolkata, daily]);
    render(SchedulesPage);
    await screen.findAllByRole('link', { name: /Far/ });
    // The card names the zone, because no title can show under the link that covers it.
    expect(screen.getByText('Asia/Kolkata · GMT+5:30')).toBeInTheDocument();
    expect(screen.queryByText('GMT+0')).toBeNull();
    expect(screen.getByText('GMT+5:30')).toHaveAttribute('title', 'Asia/Kolkata');
  });

  it('keeps an older schedule without a rule readable by its summary', async () => {
    render(SchedulesPage);
    expect(await screen.findAllByText('Mon at 11:00')).not.toHaveLength(0);
  });

  it('puts the cards and the table in a container that decides by its own width', async () => {
    render(SchedulesPage);
    const cards = await screen.findByRole('list', { name: 'Schedules' });
    const table = screen.getByRole('table', { name: 'Schedules' });
    expect(cards).toHaveClass('@min-[800px]:hidden');
    expect(table.parentElement).toHaveClass('hidden', '@min-[800px]:block');
    expect(cards.parentElement).toHaveClass('@container');
    expect(table.className).not.toContain('min-w-[620px]');
    for (const name of screen.getAllByText('Build check')) expect(name.closest('a')).toHaveAttribute('title', 'Build check');
  });

  it('counts and lists the schedules of every page', async () => {
    const many = (from: number, to: number) => Array.from({ length: to - from }, (_, index) => ({ ...daily, id: `n${from + index}`, name: `N ${from + index}`, enabled: (from + index) % 2 === 0 }));
    const urls: string[] = [];
    vi.mocked(fetch).mockImplementation(async (input: RequestInfo | URL) => {
      urls.push(String(input));
      return String(input).includes('cursor=c1') ? json({ capabilities, items: many(200, 250), next_cursor: '' }) : json({ capabilities, items: many(0, 200), next_cursor: 'c1' });
    });
    render(SchedulesPage);
    expect(await screen.findByText('125 of 250 enabled')).toBeVisible();
    expect(within(screen.getByRole('list', { name: 'Schedules' })).getAllByRole('listitem')).toHaveLength(250);
    expect(screen.getByRole('table', { name: 'Schedules' }).querySelectorAll('tbody tr')).toHaveLength(250);
    expect(urls).toHaveLength(2);
  });

  it('does not let an answer to an older question replace a newer one', async () => {
    const waiting = new Map<string, (response: Response) => void>();
    const listOf = (name: string) => json({ capabilities, items: [{ ...daily, id: name, name }], next_cursor: '' });
    vi.mocked(fetch).mockImplementation((input: RequestInfo | URL) => {
      const url = String(input);
      if (!url.includes('q=') || url.includes('q=&')) return Promise.resolve(listOf('First'));
      return new Promise<Response>((done) => { waiting.set(url, done); });
    });
    render(SchedulesPage);
    const search = await screen.findByRole('searchbox', { name: 'Search by name or ID' });
    const user = userEvent.setup();
    await user.type(search, 'a');
    fireEvent.change(search);
    await waitFor(() => expect(waiting.size).toBe(1));
    await user.click(screen.getByRole('button', { name: 'Waiting' }));
    await waitFor(() => expect(waiting.size).toBe(2));
    const [older, newer] = [...waiting.values()];
    newer(listOf('Newer'));
    expect((await screen.findAllByRole('link', { name: /Newer/ })).length).toBeGreaterThan(0);
    older(listOf('Older'));
    await new Promise((done) => setTimeout(done, 20));
    expect(screen.queryByRole('link', { name: /Older/ })).toBeNull();
    expect(screen.getAllByRole('link', { name: /Newer/ }).length).toBeGreaterThan(0);
  });

  it('does not show an answer for the filter before under the new one, nor end its loading', async () => {
    let poll!: () => void;
    const real = window.setInterval.bind(window);
    vi.spyOn(window, 'setInterval').mockImplementation(((handler: () => void, timeout?: number) => {
      if (timeout !== 5000) return real(handler, timeout);
      poll = handler;
      return 0;
    }) as typeof setInterval);
    const waiting: Array<(response: Response) => void> = [];
    const listOf = (name: string) => json({ capabilities, items: [{ ...daily, id: name, name }], next_cursor: '' });
    vi.mocked(fetch)
      .mockResolvedValueOnce(listOf('First'))
      // The log of the UI sends its lines with fetch too, some time after an earlier test wrote them.
      .mockImplementation((input: RequestInfo | URL) => String(input).includes('/api/schedules?') ? new Promise<Response>((done) => { waiting.push(done); }) : Promise.resolve(json({})));
    render(SchedulesPage);
    await screen.findAllByRole('link', { name: /First/ });
    poll();
    poll();
    await new Promise((done) => setTimeout(done, 20));
    expect(waiting, 'a poll waits for the one before it').toHaveLength(1);
    await userEvent.setup().click(screen.getByRole('button', { name: 'Problems' }));
    await waitFor(() => expect(waiting).toHaveLength(2));
    waiting[0](listOf('Everything'));
    await new Promise((done) => setTimeout(done, 20));
    expect(screen.queryByText('Everything')).toBeNull();
    expect(screen.getByText('Loading schedules…')).toBeVisible();
    waiting[1](listOf('Broken'));
    expect((await screen.findAllByRole('link', { name: /Broken/ })).length).toBeGreaterThan(0);
    poll();
    await waitFor(() => expect(waiting).toHaveLength(3));
    vi.mocked(window.setInterval).mockRestore();
  });

  it('polls again after a request that hung', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    let asked = 0;
    vi.mocked(fetch).mockImplementation((input: RequestInfo | URL, init?: RequestInit) => {
      if (!String(input).includes('/api/schedules?')) return Promise.resolve(json({}));
      if (++asked === 1) return Promise.resolve(json({ capabilities, items: [schedule], next_cursor: '' }));
      return new Promise<Response>((_, reject) => init?.signal?.addEventListener('abort', () => reject(init.signal?.reason), { once: true }));
    });
    render(SchedulesPage);
    await screen.findAllByRole('link', { name: /Build check/ });
    await vi.advanceTimersByTimeAsync(16_000);
    expect(asked).toBe(2);
    await vi.advanceTimersByTimeAsync(12_000);
    expect(asked).toBe(3);
  });

  it('does not ask for a search that is still being typed, so a failed filter shows its error', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const urls: string[] = [];
    let fail: (reason: Error) => void = () => undefined;
    vi.mocked(fetch).mockImplementation((input: RequestInfo | URL) => {
      const url = String(input);
      if (!url.includes('/api/schedules?')) return Promise.resolve(json({}));
      urls.push(url);
      if (urls.length === 1) return Promise.resolve(json({ capabilities, items: [schedule], next_cursor: '' }));
      if (urls.length === 2) return new Promise<Response>((_, reject) => { fail = reject; });
      return Promise.reject(new Error('the poll failed'));
    });
    render(SchedulesPage);
    const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime });
    await user.click(await screen.findByRole('button', { name: 'Problems' }));
    await user.type(screen.getByRole('searchbox', { name: 'Search by name or ID' }), 'x');
    await vi.advanceTimersByTimeAsync(5_000);
    expect(urls).toHaveLength(3);
    expect(urls[2]).toContain('q=&state=problem');
    expect(screen.getByText('Loading schedules…')).toBeVisible();
    fail(new Error('offline'));
    expect(await screen.findByText('offline')).toBeVisible();
    expect(screen.getByRole('button', { name: 'Try again' })).toBeVisible();
    expect(screen.queryByText('Loading schedules…')).toBeNull();
  });

  it('keeps the filters when a chip finds nothing', async () => {
    vi.mocked(fetch).mockImplementation(async (input: RequestInfo | URL) => json({ capabilities, items: String(input).includes('state=problem') ? [] : [schedule], next_cursor: '' }));
    render(SchedulesPage);
    await userEvent.setup().click(await screen.findByRole('button', { name: 'Problems' }));
    expect(await screen.findByText('No schedule matches')).toBeVisible();
    expect(screen.queryByText('No schedules yet')).toBeNull();
    expect(screen.getByRole('search', { name: 'Filter schedules' })).toBeVisible();
  });

  it('does not leave the list of the old filter under a new one that failed', async () => {
    let fails = true;
    vi.mocked(fetch).mockImplementation(async (input: RequestInfo | URL) => {
      if (String(input).includes('state=problem') && fails) throw new Error('offline');
      return json({ capabilities, items: [schedule], next_cursor: '' });
    });
    render(SchedulesPage);
    const user = userEvent.setup();
    await user.click(await screen.findByRole('button', { name: 'Problems' }));
    expect(await screen.findByText('offline')).toBeVisible();
    expect(screen.queryByRole('link', { name: /Build check/ })).toBeNull();
    expect(screen.queryByText(/of 1 enabled/)).toBeNull();
    expect(screen.getByRole('button', { name: 'Problems' })).toBeVisible();
    fails = false;
    await user.click(screen.getByRole('button', { name: 'Try again' }));
    expect(await screen.findAllByRole('link', { name: /Build check/ })).toHaveLength(2);
  });
});

describe('the Project column', () => {
  const withShop = { ...schedule, id: 'shop-run', name: 'Shop run', project: { id: 'shop', name: 'Web shop' } };
  const withGone = { ...schedule, id: 'gone-run', name: 'Gone run', project: { id: 'old', problem: 'The project cannot be used: it was removed.' } };
  beforeEach(() => { vi.stubGlobal('fetch', vi.fn(async () => json({ capabilities, items: [schedule], next_cursor: '' }))); });
  afterEach(() => vi.unstubAllGlobals());
  const serve = (items: object[]) => vi.mocked(fetch).mockImplementation(async () => json({ capabilities, items, next_cursor: '' }));
  const heads = () => screen.getAllByRole('columnheader').map((head) => head.textContent);

  it('is not there when no schedule has a project', async () => {
    const { container } = render(SchedulesPage);
    await screen.findAllByRole('link', { name: /Build check/ });
    expect(heads()).toEqual(['Name', 'When', 'Next due', 'Last run', 'On']);
    expect(container.querySelectorAll('col')).toHaveLength(5);
  });

  it('sits between When and Next due, with a link to the project and a dash for the others', async () => {
    serve([withShop, schedule]);
    render(SchedulesPage);
    await screen.findAllByRole('link', { name: /Shop run/ });
    expect(heads()).toEqual(['Name', 'When', 'Project', 'Next due', 'Last run', 'On']);
    const links = screen.getAllByRole('link', { name: /Web shop/ });
    expect(links).toHaveLength(2);
    expect(links[0]).toHaveAttribute('href', '#project/shop');
    expect(links[0]).toHaveClass('relative', 'z-10', 'truncate');
    expect(links[0]).toHaveAttribute('title', 'Web shop');
    const build = screen.getAllByRole('link', { name: /Build check/ })[1].closest('tr')!;
    expect(within(build).getByText('—', { selector: '.text-faint' })).toBeInTheDocument();
  });

  it('shows the ID when the project has no name, and the problem in red, as title and for a reader', async () => {
    serve([withGone]);
    render(SchedulesPage);
    const links = await screen.findAllByRole('link', { name: /old/ });
    expect(links[0]).toHaveAttribute('href', '#project/old');
    expect(links[0]).toHaveAttribute('title', 'The project cannot be used: it was removed.');
    expect(links[0]).toHaveClass('text-bad');
    expect(screen.getAllByText('The project cannot be used: it was removed.', { selector: '.sr-only' }).length).toBeGreaterThan(0);
  });

  it('shows the project on the phone card too', async () => {
    serve([withShop]);
    render(SchedulesPage);
    const card = (await screen.findAllByRole('link', { name: /Shop run/ }))[0].closest('li')!;
    expect(within(card).getByRole('link', { name: /Web shop/  })).toHaveAttribute('href', '#project/shop');
  });
});
