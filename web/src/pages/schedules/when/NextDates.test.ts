import { render, screen, waitFor } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { nightly } from '../../../lib/format';
import type { ScheduleDefinition } from '../api';
import NextDates from './NextDates.svelte';

const at = ['2026-12-28T02:00:00Z', '2026-12-29T02:00:00Z', '2026-12-30T02:00:00Z', '2026-12-31T02:00:00Z', '2027-01-01T02:00:00Z'];
const make = (schedule: object = { type: 'daily', at: '11:00' }, enabled = true): ScheduleDefinition =>
  ({ id: 'a', prompt: '', script: 'x', settings: { version: 1, name: 'A', enabled, timezone: 'Asia/Tokyo', schedule } } as ScheduleDefinition);
const answer = (body: object = { occurrences: at.map((date) => ({ at: date })), warnings: [] }, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } });
const calls = () => vi.mocked(fetch).mock.calls.length;

afterEach(() => vi.unstubAllGlobals());

describe('NextDates', () => {
  it('waits for the answer and then shows five dates in the zone of the schedule, with the warnings', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => answer({ occurrences: at.map((date) => ({ at: date })), warnings: [{ message: '02:30 does not exist on 29 March.' }] })));
    render(NextDates, { definition: make() });
    expect(screen.getByText('Working out the dates…')).toBeVisible();
    const list = await screen.findByRole('list', { name: 'Next dates' });
    expect(list.querySelectorAll('li')).toHaveLength(5);
    expect(list.querySelector('li')).toHaveTextContent(nightly(at[0], { timeZone: 'Asia/Tokyo' }));
    expect(screen.getByText('02:30 does not exist on 29 March.')).toBeVisible();
    expect(screen.getByRole('heading', { name: 'Next 5 dates' })).toBeVisible();
    expect(screen.queryByText(/is disabled/)).toBeNull();
  });

  it('says why the dates could not be shown', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => answer({ error: 'The hour field is invalid.' }, 422)));
    render(NextDates, { definition: make() });
    expect(await screen.findByText('The next dates could not be shown: The hour field is invalid.')).toBeVisible();
  });

  it('asks for a script only after the button is pressed', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => answer()));
    render(NextDates, { definition: make({ type: 'script' }) });
    expect(calls()).toBe(0);
    await userEvent.setup().click(screen.getByRole('button', { name: 'Show next 5 dates' }));
    expect(await screen.findByRole('list', { name: 'Next dates' })).toBeVisible();
    expect(calls()).toBe(1);
  });

  it('tells that a disabled schedule does not run on these dates', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => answer()));
    render(NextDates, { definition: make(undefined, false) });
    expect(screen.getByText('This schedule is disabled, so nothing runs on these dates until you enable it.')).toBeVisible();
    expect(await screen.findByRole('list', { name: 'Next dates' })).toBeVisible();
  });

  it('is not shown for an invalid state or unreadable settings, and asks nothing', () => {
    vi.stubGlobal('fetch', vi.fn(async () => answer()));
    const invalid = render(NextDates, { definition: make(), state: 'invalid' });
    expect(screen.queryByRole('heading', { name: 'Next 5 dates' })).toBeNull();
    invalid.unmount();
    render(NextDates, { definition: { id: 'a', prompt: '', raw_settings: '{' } });
    expect(screen.queryByRole('heading', { name: 'Next 5 dates' })).toBeNull();
    expect(calls()).toBe(0);
  });

  it('asks again for a changed definition and drops the answer for the older one', async () => {
    const waiting: Array<(response: Response) => void> = [];
    vi.stubGlobal('fetch', vi.fn(() => new Promise<Response>((done) => { waiting.push(done); })));
    const view = render(NextDates, { definition: make({ type: 'daily', at: '11:00' }) });
    await waitFor(() => expect(waiting).toHaveLength(1));
    await view.rerender({ definition: make({ type: 'daily', at: '12:00' }) });
    await waitFor(() => expect(waiting).toHaveLength(2));
    waiting[1](answer({ occurrences: [{ at: at[1] }], warnings: [] }));
    await waitFor(() => expect(screen.getByRole('list', { name: 'Next dates' }).querySelectorAll('li')).toHaveLength(1));
    waiting[0](answer());
    await new Promise((done) => setTimeout(done, 20));
    expect(screen.getByRole('list', { name: 'Next dates' }).querySelectorAll('li')).toHaveLength(1);
  });

  it('can ask again after a failure', async () => {
    vi.stubGlobal('fetch', vi.fn().mockResolvedValueOnce(answer({ error: 'Out of reach.' }, 503)).mockResolvedValueOnce(answer()));
    render(NextDates, { definition: make() });
    await userEvent.setup().click(await screen.findByRole('button', { name: 'Try again' }));
    expect(await screen.findByRole('list', { name: 'Next dates' })).toBeVisible();
    expect(screen.queryByText(/could not be shown/)).toBeNull();
    expect(screen.queryByRole('button')).toBeNull();
    expect(screen.getByRole('heading', { name: 'Next 5 dates' })).toHaveFocus();
  });

  it('keeps the button of a script with its focus, asks once at a time and tells a screen reader that the dates are there', async () => {
    let finish: (response: Response) => void = () => undefined;
    vi.stubGlobal('fetch', vi.fn(() => new Promise<Response>((done) => { finish = done; })));
    render(NextDates, { definition: make({ type: 'script' }) });
    const line = screen.getByRole('status');
    const button = screen.getByRole('button', { name: 'Show next 5 dates' });
    const user = userEvent.setup();
    await user.click(button);
    expect(line).toHaveTextContent('Working out the dates…');
    await user.click(button);
    expect(calls()).toBe(1);
    finish(answer());
    await waitFor(() => expect(line).toHaveTextContent('5 dates'));
    expect(screen.getByRole('button', { name: 'Show next 5 dates' })).toHaveFocus();
  });
});
