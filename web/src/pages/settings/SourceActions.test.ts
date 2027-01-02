import { render, screen, waitFor, within } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { get } from 'svelte/store';
import { dismiss, notices } from '../../lib/notices';
import NoticeHost from '../../lib/notices/NoticeHost.svelte';
import SourcesSettings from './SourcesSettings.svelte';
import { json, lab, service, share, team } from './source-test-data';

let server: ReturnType<typeof service>;
let user: ReturnType<typeof userEvent.setup>;

beforeEach(() => {
  get(notices).forEach((notice) => dismiss(notice.id));
  vi.useFakeTimers({ toFake: ['Date'] });
  vi.setSystemTime(new Date('2026-12-24T12:00:00Z'));
  user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime });
  server = service([share, team, lab]);
  vi.stubGlobal('fetch', server.fetcher);
  render(NoticeHost);
});
afterEach(() => {
  get(notices).forEach((notice) => dismiss(notice.id));
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

const queued = (source: string, ...names: string[]) => names.map((name) => ({ id: name, name, source }));
const row = (name: string) => screen.getByRole('button', { name: `Open ${name}` }).closest('li')!;

async function openRemoval(name = 'Team') {
  await user.click(await screen.findByRole('button', { name: `Edit ${name}` }));
  await user.click(screen.getByRole('button', { name: 'Remove this source…' }));
  return screen.findByRole('alertdialog', { name: `Remove ${name}?` });
}

describe('the list of sources', () => {
  it('says which source is down and why, and opens it', async () => {
    render(SourcesSettings);
    expect(await screen.findByText('Lab is down.')).toBeVisible();
    expect(screen.getByText(/connection refused/)).toBeVisible();
    await user.click(screen.getByRole('button', { name: 'Look into Lab' }));
    expect(screen.getByRole('dialog', { name: 'Edit Lab' })).toBeVisible();
  });

  it('shows no number of waiting files before the first listing, and no health of a source that is off', async () => {
    server.state.items = [share, { ...team, enabled: false, status: { health: 'ok', publishing: 0, copies_waiting: 0 } }];
    render(SourcesSettings);
    await screen.findByRole('button', { name: 'Edit Team' });
    expect(row('Team')).not.toHaveTextContent(/waiting/);
    expect(row('Team')).toHaveTextContent(/Off/);
    expect(row('Team')).not.toHaveTextContent(/OK/);
    await user.click(screen.getByRole('button', { name: 'Edit Team' }));
    expect(within(screen.getByRole('dialog', { name: 'Edit Team' })).getByRole('region', { name: 'Source status' })).toHaveTextContent('Prompts not counted yet');
  });

  it('sends the inbox by-name setting to Working hours', async () => {
    const onschedule = vi.fn();
    render(SourcesSettings, { onschedule });
    await screen.findByRole('button', { name: 'Edit Team' });
    expect(within(row('Inbox')).queryByRole('switch', { name: /by name/ })).toBeNull();
    await user.click(within(row('Inbox')).getByRole('button', { name: 'Off · Working hours' }));
    expect(onschedule).toHaveBeenCalledOnce();
  });

  it('locks a switch that the environment sets', async () => {
    server.state.items = [share, { ...team, environment: { enabled: 'NIGHTAGENT_SOURCE_TEAM_ENABLED' } }];
    render(SourcesSettings);
    const toggle = await screen.findByRole('switch', { name: 'Team on' });
    expect(toggle).toBeDisabled();
    expect(toggle).toHaveAttribute('title', 'Set by NIGHTAGENT_SOURCE_TEAM_ENABLED');
  });

  it('reads the list again after a change elsewhere, so that the next try is saved', async () => {
    render(SourcesSettings);
    const byName = await screen.findByRole('switch', { name: 'Run files of Team by name' });
    server.state.etag = 'two';
    await user.click(byName);
    await waitFor(() => expect(get(notices)).toEqual(expect.arrayContaining([
      expect.objectContaining({ tone: 'error', text: 'The source was not saved because the list changed elsewhere. Look again, then try once more.', detail: 'Not saved: the sources changed elsewhere. Team itself is as before.' })
    ])));
    await user.click(screen.getByRole('switch', { name: 'Run files of Team by name' }));
    await waitFor(() => expect(screen.getByRole('switch', { name: 'Run files of Team by name' })).toHaveAttribute('aria-checked', 'true'));
    expect(screen.queryByText('The source was not saved because the list changed elsewhere. Look again, then try once more.')).toBeNull();
    expect(screen.getByText('Each start now also takes files of Team by their names.')).toBeVisible();
  });

  it('offers to read the list again when that failed too', async () => {
    render(SourcesSettings);
    const byName = await screen.findByRole('switch', { name: 'Run files of Team by name' });
    server.state.etag = 'two';
    server.state.once['GET sources'] = [() => json({ error: 'offline' }, 500)];
    await user.click(byName);
    await waitFor(() => expect(get(notices)[0]).toMatchObject({ tone: 'error', text: 'The source was not saved, and the latest list could not be read.', detail: 'offline', action: { label: 'Read again' } }));
    get(notices)[0].action?.run();
    await waitFor(() => expect(get(notices)).toEqual([]));
  });
});

describe('switching a source off', () => {
  it('asks only when prompts or answers of it are under way, and names them', async () => {
    server.state.items = [share, team, { ...lab, fields: { ...lab.fields, outputs: '' } }];
    render(SourcesSettings);
    await user.click(await screen.findByRole('switch', { name: 'Team on' }));
    await waitFor(() => expect(screen.getByRole('switch', { name: 'Team on' })).toHaveAttribute('aria-checked', 'false'));
    expect(screen.queryByRole('alertdialog')).toBeNull();
    expect(screen.getByText('Team is off. Its files stay where they are.')).toBeVisible();

    server.state.queue.entries = queued('lab', '1a-lab.md');
    await user.click(screen.getByRole('switch', { name: 'Lab on' }));
    const dialog = await screen.findByRole('alertdialog', { name: 'Switch off Lab?' });
    expect(dialog).toHaveTextContent(/still run.*1a-lab\.md/i);
    expect(dialog).toHaveTextContent('Its answers stay in NightAgent, as always.');
    expect(within(dialog).getByRole('button', { name: 'Keep it on' })).toHaveFocus();
  });

  it('keeps the focus inside, closes with Escape and gives the focus back', async () => {
    server.state.queue.entries = queued('team', '1a-team.md');
    render(SourcesSettings);
    const toggle = await screen.findByRole('switch', { name: 'Team on' });
    await user.click(toggle);
    const dialog = await screen.findByRole('alertdialog', { name: 'Switch off Team?' });
    expect(dialog).toHaveTextContent(/held.*on again/i);
    await user.tab();
    expect(within(dialog).getByRole('button', { name: 'Switch off' })).toHaveFocus();
    await user.tab();
    expect(within(dialog).getByRole('button', { name: 'Keep it on' })).toHaveFocus();
    await user.keyboard('{Escape}');
    expect(screen.queryByRole('alertdialog')).toBeNull();
    await waitFor(() => expect(toggle).toHaveFocus());
    expect(server.bodies('PUT', 'sources/team')).toHaveLength(0);
  });

  it('does not hide that the queue could not be read', async () => {
    server.state.once['GET queue'] = [() => json({ error: 'offline' }, 500)];
    render(SourcesSettings);
    await user.click(await screen.findByRole('switch', { name: 'Team on' }));
    expect(await screen.findByRole('alertdialog', { name: 'Switch off Team?' })).toHaveTextContent(/queue could not be read.*still run/i);
  });
});

describe('another source under the same ID', () => {
  const other = { ...team, name: 'Depot', fields: { ...team.fields, path: '/mnt/depot' } };
  const replaced = () => { server.state.etag = 'two'; server.state.items = [share, other, lab]; };

  it('is not removed before the question was asked for it', async () => {
    server.state.queue.entries = queued('team', '1a-team.md');
    render(SourcesSettings);
    const dialog = await openRemoval();
    expect(dialog).toHaveTextContent('prompts and earlier answers stay there');
    await user.click(await within(dialog).findByRole('radio', { name: /Take them out/ }));
    replaced();
    server.state.queue = { revision: 'q2', entries: queued('team', '1a-depot.md') };
    await user.click(within(dialog).getByRole('button', { name: 'Remove source' }));
    const now = await screen.findByRole('alertdialog', { name: 'Remove Depot?' });
    expect(within(now).getByRole('alert')).toHaveTextContent('Team is now Depot at /mnt/depot/inbox, on. Different: Name, Folder. Look again, then confirm.');
    expect(await within(now).findByText('1a-depot.md')).toBeVisible();
    expect(within(now).queryByText('1a-team.md')).toBeNull();
    expect(within(now).getByRole('radio', { name: /Let them run/ })).toBeChecked();
    expect(server.state.items).toContain(other);
    await user.click(within(now).getByRole('button', { name: 'Remove source' }));
    expect(await screen.findByText('Depot was removed. 1 prompt of the queue will still run.')).toBeVisible();
  });

  it('is not switched off before the question was asked for it', async () => {
    server.state.queue.entries = queued('team', '1a-team.md');
    render(SourcesSettings);
    await user.click(await screen.findByRole('switch', { name: 'Team on' }));
    await screen.findByRole('alertdialog', { name: 'Switch off Team?' });
    replaced();
    server.state.queue.entries = [];
    await user.click(screen.getByRole('button', { name: 'Switch off' }));
    const now = await screen.findByRole('alertdialog', { name: 'Switch off Depot?' });
    expect(within(now).getByRole('alert')).toHaveTextContent('Not saved: the sources changed elsewhere. Team is now Depot at /mnt/depot/inbox');
    expect(within(now).queryByText('1a-team.md')).toBeNull();
    expect(server.state.items).toContain(other);
    await user.click(within(now).getByRole('button', { name: 'Switch off' }));
    expect(await screen.findByText('Depot is off. Its files stay where they are.')).toBeVisible();
    expect(server.bodies('PUT', 'sources/team').at(-1)).toMatchObject({ enabled: false, name: 'Depot', fields: { path: '/mnt/depot' } });
  });
});

describe('a source called inbox', () => {
  it('does not count the prompts of the share as its own', async () => {
    server.state.items = [share, { ...team, id: 'inbox', name: 'Box' }];
    server.state.queue.entries = [{ id: 's', name: '1a-share.md' }, ...queued('inbox', '1a-box.md')];
    render(SourcesSettings);
    const dialog = await openRemoval('Box');
    expect(await within(dialog).findByText('1 prompt in the queue came from it')).toBeVisible();
    expect(within(dialog).getByText('1a-box.md')).toBeVisible();
    expect(within(dialog).queryByText('1a-share.md')).toBeNull();
  });
});

describe('one request at a time', () => {
  it('opens no editor while a switch is being saved, and saves on top of the newest values', async () => {
    let release: (response: Response) => void = () => undefined;
    render(SourcesSettings);
    await screen.findByRole('button', { name: 'Edit Team' });
    server.state.once['PUT sources/team'] = [() => new Promise<Response>((resolve) => { release = resolve; })];
    await user.click(screen.getByRole('switch', { name: 'Run files of Team by name' }));
    await user.click(screen.getByRole('button', { name: 'Edit Team' }));
    expect(screen.queryByRole('dialog')).toBeNull();
    release(json({ etag: `"${server.state.etag}"`, item: { ...team, schedule_by_name: true, name: 'Crew' } }));
    await user.click(await screen.findByRole('switch', { name: 'Crew on' }));
    await waitFor(() => expect(server.bodies('PUT', 'sources/team')).toHaveLength(2));
    expect(server.bodies('PUT', 'sources/team')[1]).toMatchObject({ enabled: false, schedule_by_name: true, name: 'Crew' });
  });

  it('opens no editor between the click on a switch and its question', async () => {
    let release: (response: Response) => void = () => undefined;
    server.state.once['GET queue'] = [() => new Promise<Response>((resolve) => { release = resolve; })];
    render(SourcesSettings);
    await user.click(await screen.findByRole('switch', { name: 'Team on' }));
    await user.click(screen.getByRole('button', { name: 'Edit Team' }));
    expect(screen.queryByRole('dialog')).toBeNull();
    release(json({ revision: 'q1', entries: queued('team', '1a-team.md') }));
    expect(await screen.findByRole('alertdialog', { name: 'Switch off Team?' })).toBeVisible();
  });
});

describe('removing a source', () => {
  it('cannot be called off once it was asked for, and leaves a list that can be changed', async () => {
    let release: () => void = () => undefined;
    server.state.queue.entries = queued('team', '1a-team.md');
    render(SourcesSettings);
    const dialog = await openRemoval();
    await within(dialog).findByText('1a-team.md');
    server.state.once['DELETE sources/team'] = [() => new Promise<Response>((resolve) => {
      release = () => { server.state.items = [share, lab]; server.state.etag = 'gone'; resolve(json({ etag: '"gone"' })); };
    })];
    await user.click(within(dialog).getByRole('button', { name: 'Remove source' }));
    expect(within(dialog).getByRole('button', { name: 'Keep the source' })).toBeDisabled();
    expect(within(dialog).getByRole('radio', { name: /Take them out/ })).toBeDisabled();
    await user.keyboard('{Escape}');
    expect(dialog).toBeVisible();
    release();
    expect(await screen.findByText('Team was removed. 1 prompt of the queue will still run.')).toBeVisible();
    expect(screen.queryByRole('button', { name: 'Edit Team' })).toBeNull();
    await user.click(screen.getByRole('switch', { name: 'Run files of Lab by name' }));
    expect(await screen.findByText(/Each start now also takes files of Lab/)).toBeVisible();
  });

  it('does not remove before the queue was read, and never says that nothing is in it', async () => {
    server.state.queue.entries = queued('team', '1a-team.md', '2a-team.md');
    server.state.once['GET queue'] = [() => json({ error: 'offline' }, 500)];
    render(SourcesSettings);
    const dialog = await openRemoval();
    expect(await within(dialog).findByRole('alert')).toHaveTextContent(/queue could not be read.*offline/i);
    expect(within(dialog).getByRole('button', { name: 'Remove source' })).toBeDisabled();
    await user.click(within(dialog).getByRole('button', { name: 'Read the queue again' }));
    expect(await within(dialog).findByText('2 prompts in the queue came from it')).toBeVisible();
    expect(within(dialog).getByText('2a-team.md')).toBeVisible();
    await user.click(within(dialog).getByRole('radio', { name: /Take them out/ }));
    await user.click(within(dialog).getByRole('button', { name: 'Remove source' }));
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    expect(server.bodies('DELETE', 'sources/team')).toEqual([{ queued: 'drop', queue_revision: 'q1' }]);
    expect(screen.getByText('Team was removed. 2 prompts left the queue.')).toBeVisible();
    expect(screen.getByRole('link', { name: 'See the queue' })).toHaveAttribute('href', '#prompts/chain');
    await waitFor(() => expect(screen.getByRole('button', { name: 'Add source' })).toHaveFocus());
  });

  it('reads the queue again when prompts were added meanwhile', async () => {
    render(SourcesSettings);
    const dialog = await openRemoval();
    await waitFor(() => expect(within(dialog).getByRole('button', { name: 'Remove source' })).toBeEnabled());
    expect(within(dialog).queryByRole('radio')).toBeNull();
    server.state.queue = { revision: 'q2', entries: queued('team', '1a-new.md') };
    server.state.once['DELETE sources/team'] = [() => json({ error: 'Choose.', code: 'queued_prompts' }, 409)];
    await user.click(within(dialog).getByRole('button', { name: 'Remove source' }));
    expect(await within(dialog).findByText('1a-new.md')).toBeVisible();
    expect(within(dialog).getByRole('alert')).toHaveTextContent('The queue changed, so nothing was removed yet.');
    await user.click(within(dialog).getByRole('button', { name: 'Remove source' }));
    await waitFor(() => expect(server.bodies('DELETE', 'sources/team')).toEqual([{}, { queued: 'keep', queue_revision: 'q2' }]));
  });

  it('reads the sources again after a change elsewhere, so that the next try removes it', async () => {
    render(SourcesSettings);
    const dialog = await openRemoval();
    await waitFor(() => expect(within(dialog).getByRole('button', { name: 'Remove source' })).toBeEnabled());
    server.state.etag = 'two';
    await user.click(within(dialog).getByRole('button', { name: 'Remove source' }));
    expect(await within(dialog).findByRole('alert')).toHaveTextContent('Not removed: the sources changed elsewhere. Team itself is as before. Look again, then confirm.');
    await user.click(within(dialog).getByRole('button', { name: 'Remove source' }));
    await waitFor(() => expect(screen.queryByRole('button', { name: 'Edit Team' })).toBeNull());
  });

  it('closes only the dialog with Escape and returns to the button in the sheet', async () => {
    render(SourcesSettings);
    await openRemoval();
    await user.keyboard('{Escape}');
    expect(screen.queryByRole('alertdialog')).toBeNull();
    expect(screen.getByRole('dialog', { name: 'Edit Team' })).toBeVisible();
    await waitFor(() => expect(screen.getByRole('button', { name: 'Remove this source…' })).toHaveFocus());
  });
});

describe('copies that NightAgent stopped trying', () => {
  const gaveUp = { ...team, status: { health: 'ok' as const, publishing: 0, copies_waiting: 0, copies_failed: 3 } };

  it('are named where the source is removed, so that they are not dropped without a warning', async () => {
    server.state.items = [share, gaveUp, lab];
    render(SourcesSettings);
    const dialog = await openRemoval();
    expect(dialog).toHaveTextContent('3 answers that NightAgent stopped trying to copy will not be copied either. You can still read them in NightAgent.');
  });

  it('a copy that is running is named too, since the removal ends it for good', async () => {
    server.state.items = [share, { ...team, status: { health: 'ok' as const, publishing: 1, copies_waiting: 0, copies_failed: 0 } }, lab];
    render(SourcesSettings);
    const dialog = await openRemoval();
    expect(dialog).toHaveTextContent('A copy that is running now may not finish, and it is not tried again.');
  });

  it('are named in the sheet, and the switch-off dialog does not promise that they are copied by themselves', async () => {
    server.state.items = [share, gaveUp, lab];
    render(SourcesSettings);
    await user.click(await screen.findByRole('switch', { name: 'Team on' }));
    const dialog = await screen.findByRole('alertdialog', { name: 'Switch off Team?' });
    expect(dialog).toHaveTextContent('3 answers that NightAgent stopped trying to copy are not copied by themselves: switch it on, then use Copy now on each.');
    await user.click(within(dialog).getByRole('button', { name: 'Keep it on' }));
    await user.click(screen.getByRole('button', { name: 'Edit Team' }));
    expect(within(screen.getByRole('dialog', { name: 'Edit Team' })).getByRole('region', { name: 'Source status' })).toHaveTextContent('3 answers not copied, NightAgent stopped trying');
  });
});
