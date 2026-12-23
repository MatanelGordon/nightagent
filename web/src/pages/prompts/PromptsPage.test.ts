import { fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import PromptsPage from './PromptsPage.svelte';

const prompts = [
  { name: '1a-budget.md', chain: 'a', order: 1, slug: 'budget', options: { model: 'sonnet', max_retries: 2 }, issue: '' },
  { name: '2a-follow-up.md', chain: 'a', order: 2, slug: 'follow-up', options: {}, issue: '' },
  { name: '1b-review.md', chain: 'b', order: 1, slug: 'review', options: { timeout: '45m' }, issue: '' }
];

function response(body: unknown, status = 200) {
  return new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } });
}

describe('PromptsPage', () => {
  beforeEach(() => {
    location.hash = '#prompts';
    vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      if (url.endsWith('/api/prompts') && (!init?.method || init.method === 'GET')) return response(prompts);
      if (url.endsWith('/api/prompts/1a-budget.md') && (!init?.method || init.method === 'GET')) {
        return response({ name: '1a-budget.md', content: '---\nmodel: sonnet\nmax_retries: 2\ntimeout: 45m\nworkdir: /home/night/work\n---\n# Fix budget\n\nUse `tests`.' });
      }
      return response({}, 200);
    }));
  });
  afterEach(() => vi.unstubAllGlobals());

  it('announces loading and API errors', async () => {
    let reject!: (reason: Error) => void;
    vi.mocked(fetch).mockImplementationOnce(() => new Promise((_resolve, no) => { reject = no; }));
    render(PromptsPage);
    expect(screen.getByRole('status')).toHaveTextContent('Loading prompts');
    reject(new Error('offline'));
    expect(await screen.findByRole('alert')).toHaveTextContent('offline');
  });

  it('groups the queue and exposes future slots with keyboard tabs', async () => {
    render(PromptsPage);
    expect(await screen.findByRole('heading', { name: 'Chain a' })).toBeVisible();
    expect(screen.getByRole('heading', { name: 'Chain b' })).toBeVisible();
    const queue = screen.getByRole('tab', { name: /Queue/ });
    queue.focus();
    await fireEvent.keyDown(queue, { key: 'End' });
    expect(screen.getByRole('tab', { name: 'History' })).toHaveFocus();
    expect(screen.getByRole('status')).toHaveTextContent(/History is ready for/);
    await userEvent.setup().click(screen.getByRole('button', { name: 'Add a prompt' }));
    expect(screen.getByRole('status')).toHaveTextContent(/scheduler is being built/);
  });

  it('shows the empty queue state', async () => {
    vi.mocked(fetch).mockResolvedValueOnce(response([]));
    render(PromptsPage);
    expect(await screen.findByText('Queue is empty')).toBeVisible();
  });

  it('edits front matter and Markdown, previews, saves, and confirms delete inline', async () => {
    const user = userEvent.setup();
    render(PromptsPage);
    await user.click(await screen.findByRole('button', { name: /Edit 1a-budget/ }));
    expect(screen.getByRole('textbox', { name: 'Working folder' })).toHaveValue('/home/night/work');
    await user.click(screen.getByRole('button', { name: 'Preview' }));
    expect(screen.getByRole('region', { name: 'Markdown preview' })).toHaveTextContent('Fix budget');
    await user.click(screen.getByRole('button', { name: 'Write' }));
    await user.type(screen.getByRole('textbox', { name: 'Prompt text' }), '\nchanged');
    await user.click(screen.getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(fetch).toHaveBeenCalledWith(expect.stringContaining('/api/prompts/1a-budget.md'), expect.objectContaining({ method: 'PUT' })));
    await user.click(screen.getByRole('button', { name: 'Delete' }));
    const confirmation = screen.getByRole('alertdialog', { name: 'Delete prompt' });
    expect(within(confirmation).getByText(/cannot be undone/)).toBeVisible();
    await user.click(within(confirmation).getByRole('button', { name: 'Keep prompt' }));
    expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument();
  });
});
