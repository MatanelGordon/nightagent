import { fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import type { ChatView, LogsDB, LogsPageHooks } from '../engine';
import AskPanel from './AskPanel.svelte';
import type { ChatLoop } from './contracts';

function harness() {
  const db = {
    state: { rows: 446, load: 1 },
    query: vi.fn(async () => ({ columns: [], rows: [], more: false, ms: 1 })),
    check: vi.fn(async () => null)
  } as unknown as LogsDB;
  const page = {
    register: vi.fn(), on: vi.fn(() => () => undefined), setFilter: vi.fn(async () => ({ count: 0 })), showRow: vi.fn(), openSql: vi.fn(),
    info: { chat: { ready: true, host: 'vllm.example', model: 'qwen', limit: 10_000, reply: 2_000, rounds: 3, calls: 5, chars_per_token: 3 } }
  } as unknown as LogsPageHooks;
  let view!: ChatView;
  const question = {
    answered: true, lookups: 1, calls: 2, spent: { prompt: 100, completion: 20, ms: 10 }, finished: Promise.resolve()
  };
  const chat = {
    start: vi.fn((text: string, next: ChatView) => {
      view = next;
      next.shown.add(16);
      const step = next.step('Looking over the loaded rows…');
      step.set('Looked over 446 loaded rows');
      next.streaming(true);
      next.text(`The failure is in **TestBudgetSplit** [#16].\n\n<script>bad()</script>`);
      next.streaming(false);
      return question;
    }),
    stop: vi.fn(async () => undefined)
  } as unknown as ChatLoop;
  return { db, page, chat, question, getView: () => view };
}

describe('AskPanel', () => {
  it('keeps answers, row links and follow-up history across a Logs remount until Clear', async () => {
    const { db, page, chat } = harness();
    const mount = () => render(AskPanel, { db, page, chat, open: true });
    const first = mount();
    const user = userEvent.setup();
    await user.type(screen.getByRole('textbox'), 'What failed?{enter}');
    await screen.findByText(/120 tokens/);
    first.unmount();
    const second = mount();
    expect(screen.getByRole('button', { name: 'Open row 16' })).toBeVisible();
    await user.type(screen.getByRole('textbox'), 'Why?{enter}');
    expect(chat.start).toHaveBeenLastCalledWith('Why?', expect.any(Object), [
      { question: 'What failed?', answer: expect.stringContaining('TestBudgetSplit') }
    ]);
    await user.click(screen.getByRole('button', { name: 'Clear the conversation' }));
    second.unmount();
    mount();
    expect(screen.queryByText('What failed?')).toBeNull();
  });

  it('retains partial work but disables old row links if the range changed while away', async () => {
    const { db, page, chat, question } = harness();
    question.finished = new Promise(() => undefined);
    const first = render(AskPanel, { db, page, chat, open: true });
    await userEvent.setup().type(screen.getByRole('textbox'), 'Partial answer{enter}');
    first.unmount();
    db.state.load++;
    render(AskPanel, { db, page, chat, open: true });
    expect(screen.getByText('Earlier range')).toBeVisible();
    expect(screen.getByText('TestBudgetSplit', { selector: 'strong' })).toBeVisible();
    expect(screen.queryByRole('button', { name: 'Open row 16' })).toBeNull();
  });

  it('is an accessible responsive dialog that closes with Escape', async () => {
    const { db, page, chat } = harness();
    const close = vi.fn();
    render(AskPanel, { db, page, chat, open: true, onclose: close });
    expect(screen.getByRole('dialog', { name: 'Ask' })).toHaveAttribute('aria-modal', 'false');
    expect(screen.getByText(/vllm\.example/)).toBeVisible();
    await fireEvent.keyDown(window, { key: 'Escape' });
    expect(close).toHaveBeenCalledOnce();
  });

  it('sends with Enter, keeps Shift+Enter and IME composition, and renders safe streamed answers', async () => {
    const { db, page, chat } = harness();
    render(AskPanel, { db, page, chat, open: true });
    const field = screen.getByRole('textbox', { name: 'Your question' });
    expect(field).toHaveAttribute('placeholder', 'Ask about these rows');
    await userEvent.setup().type(field, 'Why did it fail?');
    await fireEvent.keyDown(field, { key: 'Enter', shiftKey: true });
    expect(chat.start).not.toHaveBeenCalled();
    await fireEvent.keyDown(field, { key: 'Enter', isComposing: true });
    expect(chat.start).not.toHaveBeenCalled();
    await fireEvent.keyDown(field, { key: 'Enter' });
    await waitFor(() => expect(chat.start).toHaveBeenCalledWith('Why did it fail?', expect.any(Object), []));
    expect(screen.getByText('TestBudgetSplit', { selector: 'strong' })).toBeVisible();
    expect(screen.getAllByText(/<script>bad\(\)<\/script>/)[0]).toBeVisible();
    expect(document.querySelector('script')).toBeNull();
    expect(screen.getByRole('button', { name: 'Open row 16' })).toBeVisible();
    expect(screen.getByText(/1 lookup, 2 calls, 120 tokens/)).toBeVisible();
  });

  it('counts one token, and many, as the other pages do', async () => {
    const { db, page, chat, question } = harness();
    render(AskPanel, { db, page, chat, open: true });
    question.spent = { prompt: 1, completion: 0, ms: 1 };
    await userEvent.setup().type(screen.getByRole('textbox'), 'One?{enter}');
    expect(await screen.findByText(/1 lookup, 2 calls, 1 token$/)).toBeVisible();
    question.spent = { prompt: 1200, completion: 34, ms: 1 };
    await userEvent.setup().type(screen.getByRole('textbox'), 'Many?{enter}');
    expect(await screen.findByText(/1 lookup, 2 calls, 1,234 tokens$/)).toBeVisible();
  });

  it('reports no rows, running and model error states', async () => {
    const { db, page, chat, question, getView } = harness();
    (db.state as { rows: number }).rows = 0;
    const view = render(AskPanel, { db, page, chat, open: true });
    await userEvent.setup().type(screen.getByRole('textbox', { name: 'Your question' }), 'Anything?{enter}');
    expect(screen.getByRole('alert')).toHaveTextContent('No rows are loaded');
    (db.state as { rows: number }).rows = 446;
    question.finished = new Promise(() => undefined);
    await view.rerender({ db, page, chat, open: true });
    await userEvent.setup().type(screen.getByRole('textbox', { name: 'Your question' }), 'Try again{enter}');
    expect(screen.getByRole('dialog', { name: 'Ask' })).toHaveAttribute('aria-busy', 'true');
    getView().say('The model server answered 502.', { settings: true });
    expect((await screen.findByRole('status')).textContent).toBe('The model server answered 502. Open LLM models');
  });

  it('shows a settings link when Ask is unavailable and clears a conversation', async () => {
    const { db, page, chat } = harness();
    (page as unknown as { info: unknown }).info = { chat: { ready: false, code: 'no_model', reason: 'Choose a model for Activity inquiry in Settings › LLM models.', limit: 0, reply: 0, chars_per_token: 0 } };
    render(AskPanel, { db, page, chat, open: true });
    expect(screen.getByRole('link', { name: 'Choose a model for Activity inquiry' })).toHaveAttribute('href', '#settings/models');
    expect(screen.queryByRole('textbox', { name: 'Your question' })).not.toBeInTheDocument();
    await userEvent.setup().click(screen.getByRole('button', { name: 'Clear the conversation' }));
    expect(chat.stop).toHaveBeenCalled();
  });

  it('does not carry a finishing answer into a newly loaded range', async () => {
    const { db, page, chat } = harness();
    let finish!: () => void;
    const finished = new Promise<void>(resolve => { finish = resolve; });
    (chat.start as ReturnType<typeof vi.fn>).mockReturnValueOnce({
      answered: true, lookups: 0, calls: 1, spent: { prompt: 10, completion: 5, ms: 1 }, finished
    });
    render(AskPanel, { db, page, chat, open: true });
    const field = screen.getByRole('textbox', { name: 'Your question' });
    await userEvent.setup().type(field, 'Old range{enter}');
    const load = (page.on as ReturnType<typeof vi.fn>).mock.calls.find(([name]) => name === 'load')?.[1] as () => void;
    load();
    finish();
    await waitFor(() => expect(chat.stop).toHaveBeenCalled());
    await userEvent.setup().type(field, 'New range{enter}');
    await waitFor(() => expect(chat.start).toHaveBeenLastCalledWith('New range', expect.any(Object), []));
  });
});
