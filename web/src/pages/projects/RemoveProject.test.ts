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
});
