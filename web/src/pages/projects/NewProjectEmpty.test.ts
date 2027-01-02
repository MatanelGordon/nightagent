import { render, screen, waitFor } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import NewProject from './NewProject.svelte';
import { json, project, refused } from './project-test-data';

const root = '/home/night/projects';

function answers(...bodies: Array<Response | Promise<Response>>) {
  const fetcher = vi.fn(async (_input: RequestInfo | URL, _init?: RequestInit) => bodies.shift() ?? json({}));
  vi.stubGlobal('fetch', fetcher);
  return fetcher;
}
const sent = (fetcher: ReturnType<typeof answers>) => JSON.parse(String(fetcher.mock.calls[0][1]?.body));

async function openSheet(managedRoot = root) {
  const user = userEvent.setup();
  const onadded = vi.fn();
  const onclose = vi.fn();
  const onfailed = vi.fn();
  render(NewProject, { onadded, onclose, onfailed, managedRoot });
  await screen.findByRole('dialog', { name: 'New project' });
  return { user, onadded, onclose, onfailed };
}
const existing = () => screen.getByRole('radio', { name: /An existing folder/ });
const empty = () => screen.getByRole('radio', { name: /A new empty folder/ });
const folder = () => screen.queryByRole('textbox', { name: 'Folder' });
const name = () => screen.getByRole('textbox', { name: 'Name' });
const id = () => screen.getByRole('textbox', { name: 'ID' });
const create = () => screen.getByRole('button', { name: /Create project|Creating/ });

describe('a new project in a new empty folder', () => {
  afterEach(() => { vi.unstubAllGlobals(); });

  it('offers both folders, the existing one first and chosen', async () => {
    await openSheet();
    expect(screen.getByRole('group', { name: 'The folder' })).toBeInTheDocument();
    expect(existing()).toBeChecked();
    expect(empty()).toBeEnabled();
    expect(screen.getByText('Any folder. NightAgent never deletes it.')).toBeInTheDocument();
    expect(screen.getByText(root)).toHaveClass('font-mono');
    expect(screen.getByText(/^Made in/)).toBeInTheDocument();
    expect(folder()).toBeInTheDocument();
  });

  it('disables the empty folder where prompts run through nightagent-ssh', async () => {
    const { user } = await openSheet('');
    expect(empty()).toBeDisabled();
    expect(screen.getByText('Not possible here: prompts run on another machine through nightagent-ssh.')).toBeInTheDocument();
    await user.click(empty());
    expect(existing()).toBeChecked();
    expect(folder()).toBeInTheDocument();
  });

  it('has no Folder field and no path check once the empty folder is chosen', async () => {
    const fetcher = answers(json(project('shop', 'Shop', `${root}/shop/work`), 201));
    const { user, onadded } = await openSheet();
    await user.click(empty());
    expect(folder()).not.toBeInTheDocument();
    await user.type(name(), 'Shop');
    await user.click(create());
    await waitFor(() => expect(onadded).toHaveBeenCalledTimes(1));
    expect(sent(fetcher)).toEqual({ name: 'Shop', id: 'shop', from: { kind: 'empty' } });
  });

  it('shows the folder that will be made, and says that the ID is its name', async () => {
    const { user } = await openSheet();
    await user.click(empty());
    expect(screen.queryByText(`${root}//work`)).not.toBeInTheDocument();
    expect(screen.queryByText(/\/work$/)).not.toBeInTheDocument();
    await user.type(name(), 'Web shop');
    expect(screen.getByText(`${root}/web-shop/work`)).toHaveClass('font-mono');
    expect(screen.getByText('Prompts use this. It cannot change. It is also the name of the folder.')).toBeInTheDocument();
    await user.clear(id());
    await user.type(id(), '9x');
    expect(screen.queryByText(/\/work$/)).not.toBeInTheDocument();
  });

  it('keeps what was typed when the choice is changed back and forth', async () => {
    const { user } = await openSheet();
    await user.type(folder()!, '/srv/shop');
    await user.click(empty());
    await user.click(existing());
    expect(folder()).toHaveValue('/srv/shop');
    expect(screen.getByText('Prompts use this. It cannot change.')).toBeInTheDocument();
  });

  it('counts a changed choice as typed', async () => {
    const { user, onclose } = await openSheet();
    await user.click(empty());
    await user.click(screen.getByRole('button', { name: 'Close new project' }));
    expect(screen.getByRole('alertdialog', { name: 'Discard what you typed?' })).toBeInTheDocument();
    expect(onclose).not.toHaveBeenCalled();
  });

  it('sends the folder again when the choice goes back to the existing one', async () => {
    const fetcher = answers(json(project('shop', 'Shop', '/srv/shop'), 201));
    const { user, onadded } = await openSheet();
    await user.type(folder()!, '/srv/shop');
    await user.click(empty());
    await user.click(existing());
    await user.type(name(), 'Shop');
    await user.click(create());
    await waitFor(() => expect(onadded).toHaveBeenCalled());
    expect(sent(fetcher).from).toEqual({ kind: 'folder', path: '/srv/shop' });
  });

  it('still checks the name and the ID for a new folder', async () => {
    const fetcher = answers();
    const { user } = await openSheet();
    await user.click(empty());
    await user.click(create());
    expect(fetcher).not.toHaveBeenCalled();
    expect(screen.getByText('Give it a name.')).toBeInTheDocument();
    expect(name()).toHaveFocus();
  });

  it('shows the sentence of from under the choice and puts the focus on it', async () => {
    answers(refused(422, 'invalid_project', 'The project is not valid.', { from: 'Prompts run on another machine.' }));
    const { user } = await openSheet();
    await user.click(empty());
    await user.type(name(), 'Shop');
    await user.click(create());
    expect(await screen.findByText('Prompts run on another machine.')).toBeInTheDocument();
    expect(empty()).toHaveFocus();
    expect(screen.queryByText(/Not created/)).not.toBeInTheDocument();
  });

  it('shows the sentence of the service under ID when the folder is taken', async () => {
    answers(refused(409, 'folder_taken', 'A folder named shop is already there.', { id: 'A folder named shop is already there.' }));
    const { user } = await openSheet();
    await user.click(empty());
    await user.type(name(), 'Shop');
    await user.click(create());
    expect(await screen.findByText('A folder named shop is already there.')).toBeInTheDocument();
    expect(screen.queryByText('Another project already has this folder.')).not.toBeInTheDocument();
    expect(id()).toHaveFocus();
  });

  it('closes the sheet and reports a project that was not made', async () => {
    answers(refused(503, 'create_failed', 'The projects folder does not answer. Try again from the list.'));
    const { user, onfailed, onadded } = await openSheet();
    await user.click(empty());
    await user.type(name(), ' Shop ');
    await user.click(create());
    await waitFor(() => expect(onfailed).toHaveBeenCalledWith('Shop', 'The projects folder does not answer. Try again from the list.', 'shop'));
    expect(onadded).not.toHaveBeenCalled();
    expect(screen.queryByText(/Not created/)).not.toBeInTheDocument();
  });

  it('stays busy while the failure is being handled', async () => {
    answers(refused(503, 'create_failed', 'The projects folder does not answer.'));
    const onadded = vi.fn();
    const onclose = vi.fn();
    let done: () => void = () => undefined;
    const onfailed = vi.fn(() => new Promise<void>((resolve) => { done = resolve; }));
    const user = userEvent.setup();
    render(NewProject, { onadded, onclose, onfailed, managedRoot: root });
    await screen.findByRole('dialog', { name: 'New project' });
    await user.click(empty());
    await user.type(name(), 'Shop');
    await user.click(create());
    await waitFor(() => expect(onfailed).toHaveBeenCalled());
    expect(screen.getByRole('button', { name: 'Creating…' })).toBeInTheDocument();
    expect(name()).toBeDisabled();
    done();
    await waitFor(() => expect(name()).toBeEnabled());
  });

  it('keeps every other error in the sheet', async () => {
    answers(refused(503, 'root_unavailable', 'The projects folder cannot be used.'));
    const { user, onfailed } = await openSheet();
    await user.click(empty());
    await user.type(name(), 'Shop');
    await user.click(create());
    expect(await screen.findByText('Not created: The projects folder cannot be used.')).toBeInTheDocument();
    expect(onfailed).not.toHaveBeenCalled();
    expect(create()).toBeEnabled();
  });
});
