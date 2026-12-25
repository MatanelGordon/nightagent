import { render, screen, waitFor, within } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import SettingsAssistant from './SettingsAssistant.svelte';
import { showValue, type AssistChange } from './assistant';

const values = {
  schedule: { days: ['Sunday', 'Monday', 'Tuesday', 'Wednesday', 'Thursday'], start: '17:00', stop_after: '07:30', timezone: 'Asia/Jerusalem' },
  budget: { max_retries: 3, cutoff: '' },
  report: { token: '••••••••' }
};
const info = { ready: true, model: 'qwen3', host: 'models.internal', default_prompt: 'Shipped.', request_chars: 2000, prompt_chars: 20000, reply: 4096 };
const answer = {
  changes: [
    { key: 'schedule.days', value: ['Monday', 'Tuesday', 'Wednesday', 'Thursday', 'Friday'], reason: 'Every weekday.' },
    { key: 'schedule.start', value: '22:00', reason: 'From ten at night.' },
    { key: 'schedule.stop_after', value: '06:00', reason: 'To six.' },
    { key: 'budget.max_retries', value: 5, reason: 'Retry more.' }
  ],
  rejected: [{ key: 'server.port', kind: 'refused', reason: 'The listener needs a restart. Change it by hand.' }],
  note: 'Check the time zone.'
};

function mount(props: Record<string, unknown> = {}) {
  const onapply = vi.fn((_changes: AssistChange[]) => 'Applied.');
  const onopen = vi.fn();
  const view = render(SettingsAssistant, { info, values, environment: {}, section: 'schedule', onapply, onopen, ...props });
  return { onapply, onopen, ...view };
}
const open = async (user: ReturnType<typeof userEvent.setup>) => { await user.click(screen.getByText('Settings assistant')); };
const respond = (status: number, body: unknown) => vi.mocked(fetch).mockResolvedValue(new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } }));

describe('SettingsAssistant', () => {
  beforeEach(() => { vi.stubGlobal('fetch', vi.fn()); });
  afterEach(() => { vi.unstubAllGlobals(); });

  it('is a panel that is closed until it is opened, and tells the page when it opens', async () => {
    const user = userEvent.setup();
    const { onopen } = mount();
    expect(document.querySelector('details')).not.toHaveAttribute('open');
    await open(user);
    expect(onopen).toHaveBeenCalledTimes(1);
    const request = screen.getByLabelText('What should the settings do?');
    expect(request).toBeVisible();
    expect(request).toHaveAccessibleDescription(
      expect.stringContaining('It asks qwen3 at models.internal. Only the settings')
    );
    expect(screen.getByRole('button', { name: 'Generate' })).toBeDisabled();
  });

  it('sends the request, the open tab and the descriptions of the form, and nothing else', async () => {
    const user = userEvent.setup();
    respond(200, answer);
    mount();
    await open(user);
    await user.type(screen.getByLabelText('What should the settings do?'), 'Run every weekday from 10pm to 6am');
    await user.click(screen.getByRole('button', { name: 'Generate' }));
    await screen.findByRole('list', { name: 'Proposed changes' });
    const [url, init] = vi.mocked(fetch).mock.calls[0];
    expect(String(url)).toMatch(/api\/settings\/assist$/);
    expect(init?.method).toBe('POST');
    const body = JSON.parse(String(init?.body));
    expect(Object.keys(body).sort()).toEqual(['describe', 'request', 'section']);
    expect(body).toMatchObject({ request: 'Run every weekday from 10pm to 6am', section: 'schedule' });
    expect(body.describe['schedule.start']).toMatch(/^Start\. When the nightly run starts/);
  });

  it('lists each proposal with the current and the proposed value, its reason, and a checked box', async () => {
    const user = userEvent.setup();
    respond(200, answer);
    mount();
    await open(user);
    await user.type(screen.getByLabelText('What should the settings do?'), 'x');
    await user.click(screen.getByRole('button', { name: 'Generate' }));
    const list = await screen.findByRole('list', { name: 'Proposed changes' });
    const rows = within(list).getAllByRole('listitem');
    expect(rows).toHaveLength(4);
    expect(rows[0]).toHaveTextContent('Runs on');
    expect(rows[0]).toHaveTextContent('schedule.days');
    expect(rows[0].querySelector('[data-from]')).toHaveTextContent('Sun-Thu');
    expect(rows[0].querySelector('[data-to]')).toHaveTextContent('Mon-Fri');
    expect(rows[0]).toHaveTextContent('Every weekday.');
    expect(rows[2].querySelector('[data-from]')).toHaveTextContent('07:30');
    expect(rows[2].querySelector('[data-to]')).toHaveTextContent('06:00 (+1)');
    expect(within(list).getAllByRole('checkbox').every((box) => (box as HTMLInputElement).checked)).toBe(true);
    expect(screen.getByText('Check the time zone.')).toBeVisible();
    const missed = screen.getByRole('list', { name: 'Not changed' });
    expect(missed).toHaveTextContent('server.port');
    expect(missed).toHaveTextContent('The listener needs a restart.');
  });

  it('applies only the checked proposals, and then clears the list', async () => {
    const user = userEvent.setup();
    respond(200, answer);
    const { onapply } = mount();
    await open(user);
    await user.type(screen.getByLabelText('What should the settings do?'), 'x');
    await user.click(screen.getByRole('button', { name: 'Generate' }));
    await screen.findByRole('list', { name: 'Proposed changes' });
    await user.click(screen.getByRole('checkbox', { name: 'Apply Start' }));
    expect(screen.getByRole('button', { name: 'Apply to form (3)' })).toBeEnabled();
    await user.click(screen.getByRole('button', { name: 'Apply to form (3)' }));
    expect(onapply).toHaveBeenCalledTimes(1);
    expect(onapply.mock.calls[0][0].map((change) => change.key)).toEqual(['schedule.days', 'schedule.stop_after', 'budget.max_retries']);
    expect(await screen.findByText('Applied.')).toBeVisible();
    expect(screen.queryByRole('list', { name: 'Proposed changes' })).toBeNull();
    // Only the form was filled: nothing else was sent.
    expect(fetch).toHaveBeenCalledTimes(1);
  });

  it('cannot apply when every box is cleared', async () => {
    const user = userEvent.setup();
    respond(200, { changes: [answer.changes[3]], rejected: [], note: '' });
    mount();
    await open(user);
    await user.type(screen.getByLabelText('What should the settings do?'), 'x');
    await user.click(screen.getByRole('button', { name: 'Generate' }));
    await user.click(await screen.findByRole('checkbox', { name: 'Apply Max retries' }));
    expect(screen.getByRole('button', { name: 'Apply to form' })).toBeDisabled();
  });

  it('shows the model\'s question when nothing is proposed, and an empty answer plainly', async () => {
    const user = userEvent.setup();
    respond(200, { changes: [], rejected: [], note: 'Which days do you mean?' });
    mount();
    await open(user);
    await user.type(screen.getByLabelText('What should the settings do?'), 'work days');
    await user.click(screen.getByRole('button', { name: 'Generate' }));
    expect(await screen.findByText('Which days do you mean?')).toBeVisible();
    expect(screen.queryByRole('button', { name: /Apply to form/ })).toBeNull();
    await user.click(screen.getByRole('button', { name: 'Dismiss' }));
    respond(200, { changes: [], rejected: [], note: '' });
    await user.click(screen.getByRole('button', { name: 'Generate' }));
    expect(await screen.findByText(/found nothing to change/)).toBeVisible();
  });

  it('shows that it is working, and the error when the call fails', async () => {
    const user = userEvent.setup();
    let release!: (response: Response) => void;
    vi.mocked(fetch).mockImplementationOnce(() => new Promise((resolve) => { release = resolve; }));
    mount();
    await open(user);
    await user.type(screen.getByLabelText('What should the settings do?'), 'x');
    await user.click(screen.getByRole('button', { name: 'Generate' }));
    expect(screen.getByRole('status')).toHaveTextContent('Asking the model');
    expect(screen.getByRole('button', { name: 'Generating…' })).toBeDisabled();
    release(new Response(JSON.stringify({ error: 'The model server failed: 500 boom', code: 'model_error' }), { status: 502, headers: { 'Content-Type': 'application/json' } }));
    expect(await screen.findByRole('alert')).toHaveTextContent('The model server failed: 500 boom');
    expect(screen.getByRole('button', { name: 'Generate' })).toBeEnabled();
  });

  it('says why it is off and does not call the service', async () => {
    const user = userEvent.setup();
    mount({ info: { ...info, ready: false, code: 'no_model', reason: 'Choose a model for Settings assistant in Settings › LLM models.' } });
    await open(user);
    expect(screen.getByRole('status')).toHaveTextContent('Choose a model for Settings assistant');
    await user.type(screen.getByLabelText('What should the settings do?'), 'x');
    expect(screen.getByRole('button', { name: 'Generate' })).toBeDisabled();
    expect(fetch).not.toHaveBeenCalled();
  });

  it('shows an error when the state of the assistant cannot be read', async () => {
    const user = userEvent.setup();
    mount({ info: null, infoError: 'offline' });
    await open(user);
    expect(screen.getByRole('alert')).toHaveTextContent('offline');
  });

  it('never applies a setting that the environment holds', async () => {
    const user = userEvent.setup();
    respond(200, { changes: [answer.changes[3], answer.changes[0]], rejected: [], note: '' });
    const { onapply } = mount({ environment: { 'budget.max_retries': 'NIGHTAGENT_BUDGET_MAX_RETRIES' } });
    await open(user);
    await user.type(screen.getByLabelText('What should the settings do?'), 'x');
    await user.click(screen.getByRole('button', { name: 'Generate' }));
    const locked = await screen.findByRole('checkbox', { name: 'Apply Max retries' });
    expect(locked).toBeDisabled();
    expect(locked).not.toBeChecked();
    await user.click(screen.getByRole('button', { name: 'Apply to form (1)' }));
    expect(onapply.mock.calls[0][0].map((change) => change.key)).toEqual(['schedule.days']);
  });

  it('refuses a request that is too long', async () => {
    const user = userEvent.setup();
    mount({ info: { ...info, request_chars: 10 } });
    await open(user);
    const box = screen.getByLabelText('What should the settings do?');
    expect(box).toHaveAttribute('maxlength', '10');
    await user.type(box, 'abcdefghijklmno');
    expect((box as HTMLTextAreaElement).value).toHaveLength(10);
  });

  it('sends with Ctrl+Enter', async () => {
    const user = userEvent.setup();
    respond(200, answer);
    mount();
    await open(user);
    await user.type(screen.getByLabelText('What should the settings do?'), 'x{Control>}{Enter}{/Control}');
    await waitFor(() => expect(fetch).toHaveBeenCalledTimes(1));
  });
});

describe('showValue', () => {
  it('writes values the way the form does', () => {
    expect(showValue('schedule.days', ['Sunday', 'Monday', 'Tuesday', 'Wednesday', 'Thursday'])).toBe('Sun-Thu');
    expect(showValue('schedule.days', [])).toBe('Never: no nightly run');
    expect(showValue('schedule.stop_after', '06:00', '22:00')).toBe('06:00 (+1)');
    expect(showValue('schedule.stop_after', '23:00', '22:00')).toBe('23:00');
    expect(showValue('schedule.stop_after', '')).toBe('none');
    expect(showValue('budget.cutoff', '05:00', '17:00')).toBe('05:00 (+1)');
    expect(showValue('schedule.start', '7:05')).toBe('07:05');
    expect(showValue('recurring.enabled', true)).toBe('on');
    expect(showValue('budget.exit_codes', [])).toBe('none');
    expect(showValue('budget.exit_codes', [1, 2])).toBe('1, 2');
    expect(showValue('harness.model', '')).toBe('empty');
    expect(showValue('budget.max_retries', 5)).toBe('5');
  });
});
