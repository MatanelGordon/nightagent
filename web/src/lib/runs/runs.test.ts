import { describe, expect, it, vi } from 'vitest';
import { APIError } from '../api';
import { runImmediately, startNow, startProblem, startReason, type RunInput } from './index';

const run = { id: 'run-1', started: '', finished: '', stop: '', cutoff: '', paused: false, steps: [] };

describe('run start client', () => {
  it('starts the scheduled prompts with an empty request body', async () => {
    const fetcher = vi.fn(async (_input: RequestInfo | URL, _init?: RequestInit) => new Response(JSON.stringify(run), {
      status: 201, headers: { 'Content-Type': 'application/json' }
    }));

    await expect(startNow(fetcher)).resolves.toEqual(run);
    expect(fetcher).toHaveBeenCalledOnce();
    expect(fetcher.mock.calls[0][0]).toBe(`${window.location.origin}/api/runs`);
    expect(fetcher.mock.calls[0][1]).toMatchObject({ method: 'POST', body: '{}' });
  });

  it('starts selected history directly and preserves a waiting-behind answer', async () => {
    const answer = { ...run, behind: 'older-run' };
    const fetcher = vi.fn(async (_input: RequestInfo | URL, _init?: RequestInit) => new Response(JSON.stringify(answer), {
      status: 201, headers: { 'Content-Type': 'application/json' }
    }));
    const input: RunInput = { history_steps: { run: 'old', steps: ['one.md', 'two.md'] } };

    await expect(runImmediately(input, fetcher)).resolves.toEqual(answer);
    expect(fetcher.mock.calls[0][1]).toMatchObject({ method: 'POST', body: JSON.stringify(input) });
  });

  it('starts device text and waiting files with their distinct origins', async () => {
    const fetcher = vi.fn(async (_input: RequestInfo | URL, _init?: RequestInit) => new Response(JSON.stringify(run), {
      status: 201, headers: { 'Content-Type': 'application/json' }
    }));
    const inputs: RunInput[] = [
      { name: 'device.md', content: '# Device' },
      { source: 'team', file: 'same.md', name: 'renamed.md' }
    ];

    for (const input of inputs) await runImmediately(input, fetcher);
    expect(fetcher.mock.calls.map(([, init]) => JSON.parse(String(init?.body)))).toEqual(inputs);
  });

  it.each([
    ['nothing_scheduled', 'The queue is empty. Add a prompt first.'],
    ['run_active', 'A run is already in progress.'],
    ['start_busy', 'NightAgent is still collecting prompts. Try again in a moment.'],
    ['start_failed', 'The run could not start. The Activity page has the details.'],
    ['copy_missing', 'The saved prompt is no longer available.'],
    ['fault', 'NightAgent could not save its state. Restart it.']
  ])('maps %s to safe guidance', (code, text) => {
    expect(startProblem(new APIError('raw server text', new Response(null, { status: 409 }), code))).toEqual({ code, text });
  });

  it('names the invalid prompt using the server safe sentence', () => {
    const text = 'prompts/nightly.md cannot run: its front matter is invalid.';
    expect(startProblem(new APIError(text, new Response(null, { status: 409 }), 'invalid_prompt'))).toEqual({
      code: 'invalid_prompt', text
    });
  });

  it('uses fixed guidance when an invalid prompt has no safe sentence', () => {
    expect(startProblem(new APIError('', new Response(null, { status: 409 }), 'invalid_prompt'))).toEqual({
      code: 'invalid_prompt', text: 'A prompt cannot run. Check it and try again.'
    });
  });

  it('never exposes unknown error text', () => {
    expect(startProblem(new Error('private upstream detail'))).toEqual({
      code: '', text: 'The run could not start. Try again or check the Activity page.'
    });
    expect(startProblem(new APIError('private server detail', new Response(null, { status: 500 }), 'new_code'))).toEqual({
      code: 'new_code', text: 'The run could not start. Try again or check the Activity page.'
    });
  });

  it('explains only unavailable start states', () => {
    expect(startReason()).toBe('');
    expect(startReason({ ok: true })).toBe('');
    expect(startReason({ ok: false, code: 'nothing_scheduled' })).toBe('The queue is empty');
    expect(startReason({ ok: false, code: 'run_active' })).toBe('A run is in progress');
    expect(startReason({ ok: false, code: 'fault' })).toBe('NightAgent could not save its state. Restart it.');
  });
});
