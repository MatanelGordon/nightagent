import { fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import NewProject from './NewProject.svelte';
import { json, project, refused } from './project-test-data';

function answers(...bodies: Array<Response | Promise<Response>>) {
  const fetcher = vi.fn(async (_input: RequestInfo | URL, _init?: RequestInit) => bodies.shift() ?? json({}));
  vi.stubGlobal('fetch', fetcher);
  return fetcher;
}
const sent = (fetcher: ReturnType<typeof answers>) => JSON.parse(String(fetcher.mock.calls[0][1]?.body));

async function openSheet() {
  const user = userEvent.setup();
  const onadded = vi.fn();
  const onclose = vi.fn();
  render(NewProject, { onadded, onclose });
  await screen.findByRole('dialog', { name: 'New project' });
  return { user, onadded, onclose };
}
const folder = () => screen.getByRole('textbox', { name: 'Folder' });
const name = () => screen.getByRole('textbox', { name: 'Name' });
const id = () => screen.getByRole('textbox', { name: 'ID' });
const create = () => screen.getByRole('button', { name: /Create project|Creating/ });

describe('a new project', () => {
  afterEach(() => { vi.unstubAllGlobals(); });

  it('shows the only choice and the fields with their help', async () => {
    await openSheet();
    expect(screen.getByText('An existing folder')).toBeInTheDocument();
    expect(screen.getByText('Any folder. NightAgent never deletes it.')).toBeInTheDocument();
    expect(screen.queryByRole('radio')).not.toBeInTheDocument();
    expect(folder()).toHaveAttribute('placeholder', '/srv/work/shop');
    expect(folder()).toHaveClass('font-mono');
    expect(screen.getByText('The full path. It must exist.')).toBeInTheDocument();
    expect(name()).toHaveAttribute('placeholder', 'Web shop');
    expect(id()).toHaveAttribute('placeholder', 'web-shop');
    expect(screen.getByText('Prompts use this. It cannot change.')).toBeInTheDocument();
    expect(screen.getByRole('textbox', { name: 'Description, optional' })).toHaveAttribute('placeholder', 'What is this, who uses it, and what must never happen?');
    expect(screen.getByText('It is not added to prompts.')).toBeInTheDocument();
  });

  it('creates the project with the typed values and hands over the answer', async () => {
    const created = { ...project('web-shop', 'Web shop', '/srv/work/shop'), warnings: ['The folder is not a git repository.'] };
    const fetcher = answers(json(created, 201));
    const { user, onadded } = await openSheet();
    await user.type(folder(), ' /srv/work/shop ');
    await user.type(name(), ' Web shop ');
    await user.type(screen.getByRole('textbox', { name: /Description/ }), 'The shop.');
    await user.click(create());
    await waitFor(() => expect(onadded).toHaveBeenCalledWith(created));
    expect(String(fetcher.mock.calls[0][0])).toMatch(/\/api\/projects$/);
    expect(fetcher.mock.calls[0][1]?.method).toBe('POST');
    expect(new Headers(fetcher.mock.calls[0][1]?.headers).has('If-Match')).toBe(false);
    expect(sent(fetcher)).toEqual({ name: 'Web shop', id: 'web-shop', from: { kind: 'folder', path: '/srv/work/shop' }, description: 'The shop.' });
  });

  it('leaves out an empty description', async () => {
    const fetcher = answers(json(project('shop', 'Shop', '/srv/shop'), 201));
    const { user } = await openSheet();
    await user.type(folder(), '/srv/shop');
    await user.type(name(), 'Shop');
    await user.click(create());
    await waitFor(() => expect(fetcher).toHaveBeenCalled());
    expect(sent(fetcher)).not.toHaveProperty('description');
  });

  it('lets the ID follow the name until it is typed in, and again when it is emptied', async () => {
    const { user } = await openSheet();
    await user.type(name(), 'My Big  Shop!');
    expect(id()).toHaveValue('my-big-shop');
    await user.clear(name());
    await user.type(name(), 'A'.repeat(40));
    expect(id()).toHaveValue('a'.repeat(32));
    await user.clear(id());
    await user.type(id(), 'mine');
    await user.type(name(), ' more');
    expect(id()).toHaveValue('mine');
    await user.clear(id());
    await user.type(name(), 'x');
    expect(id()).toHaveValue(`${'a'.repeat(32)}`.slice(0, 32));
    await user.clear(name());
    await user.type(name(), 'Again');
    expect(id()).toHaveValue('again');
  });

  it('says that an ID from a name with a digit first is refused', async () => {
    const fetcher = answers();
    const { user } = await openSheet();
    await user.type(folder(), '/srv/x');
    await user.type(name(), '2 shops');
    expect(id()).toHaveValue('2-shops');
    expect(screen.getByText('Small letters, digits and dashes, starting with a letter.')).toBeInTheDocument();
    await user.click(create());
    expect(fetcher).not.toHaveBeenCalled();
    expect(id()).toHaveAttribute('aria-invalid', 'true');
  });

  it('checks before sending, and puts the focus on the first wrong field', async () => {
    const fetcher = answers();
    const { user } = await openSheet();
    await user.click(create());
    expect(fetcher).not.toHaveBeenCalled();
    expect(screen.getByText('Use a full path that starts with /.')).toBeInTheDocument();
    expect(screen.getByText('Give it a name.')).toBeInTheDocument();
    expect(screen.getByText('Small letters, digits and dashes, starting with a letter.')).toBeInTheDocument();
    expect(folder()).toHaveAttribute('aria-invalid', 'true');
    expect(folder()).toHaveFocus();
    await user.type(folder(), '/');
    expect(screen.queryByText('Use a full path that starts with /.')).not.toBeInTheDocument();
    expect(folder()).not.toHaveAttribute('aria-invalid');
    expect(screen.getByText('Give it a name.')).toBeInTheDocument();
  });

  it('sends any ID that the service allows, also with two dashes or one at the end', async () => {
    const fetcher = answers(json(project('web--shop-', 'Web shop', '/srv/work/shop'), 201));
    const { user, onadded } = await openSheet();
    await user.type(folder(), '/srv/work/shop');
    await user.type(name(), 'Web shop');
    await user.clear(id());
    await user.type(id(), 'web--shop-');
    await user.click(create());
    await waitFor(() => expect(onadded).toHaveBeenCalled());
    expect(sent(fetcher).id).toBe('web--shop-');
  });

  it('counts a name of spaces as no name', async () => {
    const fetcher = answers();
    const { user } = await openSheet();
    await user.type(folder(), '  /srv/x');
    await user.type(name(), '   ');
    await user.click(create());
    expect(fetcher).not.toHaveBeenCalled();
    expect(screen.getByText('Give it a name.')).toBeInTheDocument();
    expect(name()).toHaveFocus();
  });

  async function fill(user: ReturnType<typeof userEvent.setup>) {
    await user.type(folder(), '/srv/shop');
    await user.type(name(), 'Shop');
    await user.type(screen.getByRole('textbox', { name: /Description/ }), 'Keep me');
    await user.click(create());
  }

  it('shows the sentence of the service under its field and keeps what was typed', async () => {
    answers(refused(422, 'invalid_project', 'The project is not valid.', { name: 'That name is too long.', from: 'The folder is not a folder.' }));
    const { user } = await openSheet();
    await fill(user);
    expect(await screen.findByText('That name is too long.')).toBeInTheDocument();
    // "from" stands under Folder, and the focus goes to the first wrong field.
    expect(screen.getByText('The folder is not a folder.')).toBeInTheDocument();
    expect(folder()).toHaveFocus();
    expect(name()).toHaveAttribute('aria-invalid', 'true');
    expect(folder()).toHaveValue('/srv/shop');
    expect(name()).toHaveValue('Shop');
    expect(screen.getByRole('textbox', { name: /Description/ })).toHaveValue('Keep me');
    expect(screen.queryByText(/Not created/)).not.toBeInTheDocument();
    expect(create()).toBeEnabled();
    await user.type(name(), 'x');
    expect(screen.queryByText('That name is too long.')).not.toBeInTheDocument();
  });

  it('says in its own words that the ID was used', async () => {
    answers(refused(409, 'id_exists', 'Project id exists.', { id: 'Project id exists.' }));
    const { user } = await openSheet();
    await fill(user);
    expect(await screen.findByText('This ID is or was in use. Old runs still name it.')).toBeInTheDocument();
    expect(screen.queryByText('Project id exists.')).not.toBeInTheDocument();
    expect(id()).toHaveFocus();
  });

  it('says in its own words that another project has the folder', async () => {
    answers(refused(409, 'folder_taken', 'Folder taken.', { path: 'Folder taken.' }));
    const { user } = await openSheet();
    await fill(user);
    expect(await screen.findByText('Another project already has this folder.')).toBeInTheDocument();
    expect(folder()).toHaveFocus();
  });

  it('shows an error without a field at the top and does not double the full stop', async () => {
    answers(refused(503, 'no_answer', 'NightAgent did not answer.'));
    const { user } = await openSheet();
    await fill(user);
    const alert = await screen.findByText('Not created: NightAgent did not answer.');
    expect(alert.closest('[role="alert"]')).not.toBeNull();
    expect(folder()).toHaveValue('/srv/shop');
    expect(create()).toBeEnabled();
  });

  it('shows a field the sheet does not have as an alert', async () => {
    answers(refused(422, 'invalid_project', 'The project is not valid', { machine: 'No such machine.' }));
    const { user } = await openSheet();
    await fill(user);
    expect(await screen.findByText('Not created: The project is not valid.')).toBeInTheDocument();
  });

  it('sends only one request while it creates', async () => {
    let finish: (response: Response) => void = () => undefined;
    const fetcher = answers(new Promise<Response>((resolve) => { finish = resolve; }));
    const { user, onadded } = await openSheet();
    await fill(user);
    const button = screen.getByRole('button', { name: 'Creating…' });
    expect(button).toBeDisabled();
    await user.click(button);
    expect(fetcher).toHaveBeenCalledTimes(1);
    // Nothing closes the sheet meanwhile.
    await user.click(screen.getByRole('button', { name: 'Close new project' }));
    expect(screen.getByRole('dialog', { name: 'New project' })).toBeInTheDocument();
    expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument();
    finish(json(project('shop', 'Shop', '/srv/shop'), 201));
    await waitFor(() => expect(onadded).toHaveBeenCalledTimes(1));
  });

  it('asks before it drops what was typed', async () => {
    const { user, onclose } = await openSheet();
    await user.type(name(), 'Shop');
    await user.click(screen.getByRole('button', { name: 'Close new project' }));
    expect(screen.getByRole('alertdialog', { name: 'Discard what you typed?' })).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Keep editing' }));
    expect(name()).toHaveValue('Shop');
    expect(onclose).not.toHaveBeenCalled();
    await user.click(screen.getByRole('button', { name: 'Close new project' }));
    await user.click(screen.getByRole('button', { name: 'Discard' }));
    expect(onclose).toHaveBeenCalledTimes(1);
  });

  it('closes at once when nothing was typed, with Cancel too', async () => {
    const { user, onclose } = await openSheet();
    await user.click(screen.getByRole('button', { name: 'Cancel' }));
    expect(onclose).toHaveBeenCalledTimes(1);
    expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument();
  });

  it('creates with Enter, but not with the Enter that ends a word of an input method', async () => {
    const fetcher = answers(json(project('shop', 'Shop', '/srv/shop'), 201));
    const { user, onadded } = await openSheet();
    await user.type(folder(), '/srv/shop');
    await user.type(name(), 'Shop');
    await fireEvent.keyDown(name(), { key: 'Enter', isComposing: true });
    expect(fetcher).not.toHaveBeenCalled();
    await user.type(name(), '{Enter}');
    await waitFor(() => expect(onadded).toHaveBeenCalledTimes(1));
  });

  it('drops the error of the last try when it is tried again', async () => {
    answers(refused(409, 'folder_taken', 'Taken.', { path: 'Taken.' }), refused(503, 'no_answer', 'This folder does not answer.'));
    const { user } = await openSheet();
    await user.type(folder(), '/srv/shop');
    await user.type(name(), 'Shop');
    await user.click(create());
    expect(await screen.findByText('Another project already has this folder.')).toBeInTheDocument();
    await user.click(create());
    expect(await screen.findByText('Not created: This folder does not answer.')).toBeInTheDocument();
    expect(screen.queryByText('Another project already has this folder.')).not.toBeInTheDocument();
    expect(folder()).not.toHaveAttribute('aria-invalid');
  });

  it('asks when the person leaves the section with something typed', async () => {
    const { user } = await openSheet();
    await user.type(name(), 'Shop');
    const link = document.createElement('a');
    link.href = '#settings/sources';
    document.body.append(link);
    await user.click(link);
    link.remove();
    expect(screen.getByRole('alertdialog', { name: 'Discard what you typed?' })).toBeInTheDocument();
  });

  it('fills the folder from the picker, and a typed path still works', async () => {
    const view = { path: '/srv/picked', place: '/srv', places: [{ name: 'Srv', path: '/srv' }], folders: [], writable: true };
    const fetcher = vi.fn(async (input: RequestInfo | URL) => String(input).includes('fs/dirs') ? json(view) : json({}));
    vi.stubGlobal('fetch', fetcher);
    const { user } = await openSheet();
    await user.click(screen.getByRole('button', { name: 'Choose…' }));
    const picker = await screen.findByRole('dialog', { name: 'Choose the project folder' });
    await waitFor(() => expect(within(picker).getByRole('button', { name: 'Use this folder' })).toBeEnabled());
    await user.click(within(picker).getByRole('button', { name: 'Use this folder' }));
    expect(folder()).toHaveValue('/srv/picked');
    expect(folder()).toHaveFocus();
    expect(screen.queryByRole('dialog', { name: 'Choose the project folder' })).not.toBeInTheDocument();
    await user.clear(folder());
    await user.type(folder(), '/elsewhere');
    expect(folder()).toHaveValue('/elsewhere');
  });
});
