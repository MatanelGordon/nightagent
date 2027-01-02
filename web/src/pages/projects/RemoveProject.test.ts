import { render, screen, waitFor } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import RemoveProject from './RemoveProject.svelte';
import { json, project, refused } from './project-test-data';

const shop = project('shop', 'Shop site', '/srv/shop');
const tagged = (body: unknown, tag = '"7"', status = 200) => json(body, status, { ETag: tag });

function answers(...bodies: Array<Response | Promise<Response>>) {
  const fetcher = vi.fn(async (_input: RequestInfo | URL, _init?: RequestInit) => bodies.shift() ?? json({}));
  vi.stubGlobal('fetch', fetcher);
  return fetcher;
}
function show() {
  const handlers = { onclose: vi.fn(), onremoved: vi.fn(), onstale: vi.fn() };
  const { unmount } = render(RemoveProject, { project: shop, ...handlers });
  return { ...handlers, unmount };
}
const remove = () => screen.getByRole('button', { name: 'Remove' });

describe('removing a project', () => {
  afterEach(() => { vi.unstubAllGlobals(); });

  it('reads the project first and shows its name and folder as they are now', async () => {
    const fetcher = answers(tagged({ ...shop, name: 'Shop (new name)', path: '/srv/moved' }));
    show();
    expect(await screen.findByRole('alertdialog', { name: 'Remove Shop (new name) from NightAgent?' })).toBeInTheDocument();
    expect(String(fetcher.mock.calls[0][0])).toMatch(/\/api\/projects\/shop$/);
    expect(screen.getByText('/srv/moved')).toHaveClass('font-mono');
    expect(screen.getByRole('alertdialog')).toHaveTextContent('NightAgent forgets the name, description and defaults. /srv/moved stays exactly as it is. Old runs keep the name.');
    expect(screen.getByRole('button', { name: 'Keep the project' })).toHaveFocus();
    expect(remove()).toBeEnabled();
  });

  it('cannot remove before the project is read', async () => {
    let finish: (response: Response) => void = () => undefined;
    const fetcher = answers(new Promise<Response>((resolve) => { finish = resolve; }));
    show();
    expect(screen.getByRole('alertdialog', { name: 'Remove Shop site from NightAgent?' })).toBeInTheDocument();
    expect(remove()).toBeDisabled();
    expect(fetcher).toHaveBeenCalledTimes(1);
    finish(tagged(shop));
    await waitFor(() => expect(remove()).toBeEnabled());
  });

  it('removes with the tag it read and hands over the list of the answer', async () => {
    const rest = { items: [project('docs', 'Docs', '/srv/docs')] };
    const fetcher = answers(tagged(shop, '"tag-9"'), json(rest));
    const { onremoved, onstale } = show();
    await waitFor(() => expect(remove()).toBeEnabled());
    await userEvent.setup().click(remove());
    await waitFor(() => expect(onremoved).toHaveBeenCalledWith(rest, 'Shop site was removed. Its folder is still there.'));
    const [url, init] = fetcher.mock.calls[1];
    expect(String(url)).toMatch(/\/api\/projects\/shop$/);
    expect(init?.method).toBe('DELETE');
    expect(new Headers(init?.headers).get('If-Match')).toBe('"tag-9"');
    expect(init?.body).toBe('{}');
    expect(onstale).not.toHaveBeenCalled();
  });

  it('sends one request only and lets nothing close the dialog while it removes', async () => {
    let finish: (response: Response) => void = () => undefined;
    const fetcher = answers(tagged(shop), new Promise<Response>((resolve) => { finish = resolve; }));
    const { onclose, onremoved } = show();
    await waitFor(() => expect(remove()).toBeEnabled());
    const user = userEvent.setup();
    await user.click(remove());
    expect(screen.getByRole('button', { name: 'Removing…' })).toBeDisabled();
    await user.click(screen.getByRole('button', { name: 'Removing…' }));
    await user.click(screen.getByRole('button', { name: 'Keep the project' }));
    await user.keyboard('{Escape}');
    expect(onclose).not.toHaveBeenCalled();
    expect(fetcher).toHaveBeenCalledTimes(2);
    finish(json({ items: [] }));
    await waitFor(() => expect(onremoved).toHaveBeenCalledTimes(1));
  });

  it('keeps the project with the safe button', async () => {
    answers(tagged(shop));
    const { onclose } = show();
    await userEvent.setup().click(await screen.findByRole('button', { name: 'Keep the project' }));
    expect(onclose).toHaveBeenCalled();
  });

  it('says so and reads the list again when the tag is old', async () => {
    answers(tagged(shop), refused(412, 'revision_changed', 'The projects changed.'));
    const { onstale, onremoved } = show();
    await waitFor(() => expect(remove()).toBeEnabled());
    await userEvent.setup().click(remove());
    await waitFor(() => expect(onstale).toHaveBeenCalledWith('Shop site was changed somewhere else, so it was not removed.', 'warning'));
    expect(onremoved).not.toHaveBeenCalled();
  });

  it('says that it was removed already when the answer is 404', async () => {
    answers(tagged(shop), refused(404, 'not_found', 'No such project.'));
    const { onstale } = show();
    await waitFor(() => expect(remove()).toBeEnabled());
    await userEvent.setup().click(remove());
    await waitFor(() => expect(onstale).toHaveBeenCalledWith('Shop site was already removed.', 'info'));
  });

  it('says that it was removed already when the read shows a removed project', async () => {
    answers(tagged({ ...shop, state: 'removed' }));
    const { onstale } = show();
    await waitFor(() => expect(onstale).toHaveBeenCalledWith('Shop site was already removed.', 'info'));
  });

  it('says that it was removed already when the read is 404', async () => {
    answers(refused(404, 'not_found', 'No such project.'));
    const { onstale } = show();
    await waitFor(() => expect(onstale).toHaveBeenCalledWith('Shop site was already removed.', 'info'));
  });

  it('says nothing when the answer of the read comes after the dialog was closed', async () => {
    for (const late of [refused(404, 'not_found', 'No such project.'), tagged({ ...shop, state: 'removed' })]) {
      let finish: (response: Response) => void = () => undefined;
      answers(new Promise<Response>((resolve) => { finish = resolve; }));
      const { onstale, unmount } = show();
      unmount();
      finish(late);
      await new Promise((resolve) => setTimeout(resolve, 0));
      expect(onstale).not.toHaveBeenCalled();
    }
  });

  it('shows another error in the dialog and allows another try', async () => {
    const fetcher = answers(tagged(shop), refused(503, 'no_answer', 'NightAgent did not answer.'), json({ items: [] }));
    const { onremoved, onclose } = show();
    await waitFor(() => expect(remove()).toBeEnabled());
    const user = userEvent.setup();
    await user.click(remove());
    expect(await screen.findByText('Not removed: NightAgent did not answer.')).toBeInTheDocument();
    expect(onclose).not.toHaveBeenCalled();
    await user.click(remove());
    await waitFor(() => expect(onremoved).toHaveBeenCalled());
    expect(fetcher).toHaveBeenCalledTimes(3);
  });

  it('shows a read error with a way to try again', async () => {
    const fetcher = answers(refused(503, 'projects_unavailable', 'NightAgent cannot read the projects.'), tagged(shop));
    show();
    expect(await screen.findByText(/NightAgent cannot read the projects\./)).toBeInTheDocument();
    expect(remove()).toBeDisabled();
    await userEvent.setup().click(screen.getByRole('button', { name: 'Try again' }));
    await waitFor(() => expect(remove()).toBeEnabled());
    expect(screen.queryByText(/cannot read the projects/)).not.toBeInTheDocument();
    expect(fetcher).toHaveBeenCalledTimes(2);
  });
  describe('when something uses the project', () => {
    const uses = (extra: Record<string, unknown> = {}) => ({ runs: [{ run: '2027-01-02_0100', step: '01a-shop.md' }], queue: [{ id: 'q1', name: 'shop.md' }], schedules: [{ id: 'nightly', name: 'Nightly', enabled: false }], unknown: [], ...extra });
    const inUse = (list: unknown) => json({ error: 'Shop site is used, so it was not removed.', code: 'project_in_use', retryable: false, in_use: list }, 409);

    it('lists the runs, prompts and schedules under the error, and allows another try', async () => {
      const fetcher = answers(tagged(shop), inUse(uses()), json({ items: [] }));
      const { onremoved } = show();
      await waitFor(() => expect(remove()).toBeEnabled());
      const user = userEvent.setup();
      await user.click(remove());
      const error = await screen.findByText('Not removed: something still uses this project.');
      const list = screen.getByText('Prompts in the chain');
      expect(error.compareDocumentPosition(list) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
      expect(screen.getByText('Remove them, or choose another project for them.')).toBeInTheDocument();
      expect(screen.getByRole('link', { name: '01a-shop.md in 2027-01-02_0100' })).toHaveAttribute('href', '#step/2027-01-02_0100/01a-shop.md');
      expect(screen.getByText('shop.md')).toBeInTheDocument();
      expect(screen.getByText('Nightly (off)')).toBeInTheDocument();
      expect(remove()).toBeEnabled();
      await user.click(remove());
      await waitFor(() => expect(onremoved).toHaveBeenCalled());
      expect(fetcher).toHaveBeenCalledTimes(3);
      expect(screen.queryByText('Nightly (off)')).not.toBeInTheDocument();
    });

    it('says of a canceled step that it has not stopped yet', async () => {
      answers(tagged(shop), inUse(uses({ runs: [{ run: '2027-01-02_0100', step: '01a-shop.md', stopping: true }] })));
      show();
      await waitFor(() => expect(remove()).toBeEnabled());
      await userEvent.setup().click(remove());
      expect(await screen.findByText('Canceled steps that still work')).toBeInTheDocument();
      expect(screen.getByText('Wait until they have stopped. If one does not stop, restart NightAgent.')).toBeInTheDocument();
      expect(screen.queryByText('Runs')).not.toBeInTheDocument();
    });

    it('shows at most five of each kind and counts the rest', async () => {
      const many = Array.from({ length: 8 }, (_, index) => ({ id: `q${index}`, name: `prompt-${index}.md` }));
      answers(tagged(shop), inUse(uses({ queue: many })));
      show();
      await waitFor(() => expect(remove()).toBeEnabled());
      await userEvent.setup().click(remove());
      expect(await screen.findByText('prompt-4.md')).toBeInTheDocument();
      expect(screen.queryByText('prompt-5.md')).not.toBeInTheDocument();
      expect(screen.getByText('and 3 more')).toBeInTheDocument();
    });

    it('does not block Remove when the read already shows a use', async () => {
      answers(tagged({ ...shop, status: { folder: 'ok', in_use: uses() } }));
      show();
      await waitFor(() => expect(remove()).toBeEnabled());
    });

    it('shows only the sentence when the answer has no list', async () => {
      answers(tagged(shop), json({ error: 'The schedules cannot be read.', code: 'project_in_use', retryable: true }, 409));
      show();
      await waitFor(() => expect(remove()).toBeEnabled());
      await userEvent.setup().click(remove());
      expect(await screen.findByText('Not removed: The schedules cannot be read.')).toBeInTheDocument();
      expect(screen.queryByText('Schedules')).not.toBeInTheDocument();
    });

    it('says what else is not known beside the list, and the whole sentence without one', async () => {
      const unknown = ['The folder of the schedules cannot be read.'];
      answers(tagged(shop), inUse(uses({ unknown })), inUse({ runs: [], queue: [], schedules: [], unknown }));
      show();
      await waitFor(() => expect(remove()).toBeEnabled());
      const user = userEvent.setup();
      await user.click(remove());
      expect(await screen.findByText('Not removed: something still uses this project. The folder of the schedules cannot be read.')).toBeInTheDocument();
      await user.click(remove());
      expect(await screen.findByText('Not removed: Shop site is used, so it was not removed.')).toBeInTheDocument();
      expect(screen.queryByText('Schedules')).not.toBeInTheDocument();
    });
  });
});
