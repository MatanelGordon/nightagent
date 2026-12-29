import { fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import Breadcrumb from './Breadcrumb.svelte';
import Button from './Button.svelte';
import Chip from './Chip.svelte';
import Dialog from './Dialog.svelte';
import Drawer from './Drawer.svelte';
import Empty from './Empty.svelte';
import Field from './Field.svelte';
import Float from './Float.svelte';
import Icon from './Icon.svelte';
import IconButton from './IconButton.svelte';
import IconSprite from './IconSprite.svelte';
import Kv from './Kv.svelte';
import Menu from './Menu.svelte';
import Panel from './Panel.svelte';
import Popover from './Popover.svelte';
import SearchField from './SearchField.svelte';
import Segmented from './Segmented.svelte';
import Sheet from './Sheet.svelte';
import Status from './Status.svelte';
import Switch from './Switch.svelte';
import Table from './Table.svelte';
import TableHarness from './TableHarness.svelte';
import Tabs from './Tabs.svelte';
import TimeZone from './TimeZone.svelte';

describe('shared UI', () => {
  it('shows failure as a danger pill with an icon', () => {
    render(Status, { state: 'failed' });
    const pill = screen.getByRole('status');
    expect(pill).toHaveTextContent('Failed');
    expect(pill).toHaveClass('text-bad', 'bg-bad/10');
    expect(pill.querySelector('use')).toHaveAttribute('href', '#i-x');
  });

  it('offers compact and danger button styles', () => {
    render(Button, { label: 'Remove', variant: 'danger', size: 'compact' });
    expect(screen.getByRole('button', { name: 'Remove' })).toHaveClass('btn-danger', 'control-compact');
  });

  it('Dialog keeps the focus on the safe answer and marks a dangerous one', async () => {
    const close = vi.fn(), confirm = vi.fn();
    const user = userEvent.setup();
    render(Dialog, { title: 'Discard changes?', cancel: 'Keep editing', confirm: 'Discard changes', danger: true, onclose: close, onconfirm: confirm });
    expect(screen.getByRole('button', { name: 'Keep editing' })).toHaveFocus();
    expect(screen.getByRole('button', { name: 'Discard changes' })).toHaveClass('btn-danger');
    await user.click(screen.getByRole('button', { name: 'Discard changes' }));
    expect(confirm).toHaveBeenCalledOnce();
    expect(close).not.toHaveBeenCalled();
  });

  it('Dialog says why its answer failed above its buttons and stays open', async () => {
    const view = render(Dialog, { title: 'Remove plan.md?', confirm: 'Remove', onclose: vi.fn(), onconfirm: vi.fn() });
    const dialog = screen.getByRole('alertdialog', { name: 'Remove plan.md?' });
    expect(within(dialog).queryByRole('alert')).toBeNull();
    await view.rerender({ error: 'Nothing was removed: the queue changed meanwhile.' });
    const alert = within(dialog).getByRole('alert');
    expect(alert).toHaveTextContent('Nothing was removed: the queue changed meanwhile.');
    expect(alert.compareDocumentPosition(within(dialog).getByRole('button', { name: 'Remove' })) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  });

  it('Switch is one control: 44 px on a phone, and it passes on what a form needs', async () => {
    const change = vi.fn();
    render(Switch, { label: 'By name', checked: true, onchange: change, id: 'setting-by-name', 'data-key': 'folders.schedule_by_name', 'aria-invalid': 'true', class: '-ml-1.5' });
    const control = screen.getByRole('switch', { name: 'By name' });
    expect(control).toHaveClass('h-control', 'max-[800px]:h-11', '-ml-1.5');
    expect(control).toHaveAttribute('id', 'setting-by-name');
    expect(control).toHaveAttribute('data-key', 'folders.schedule_by_name');
    expect(control).toHaveAttribute('aria-invalid', 'true');
    await userEvent.setup().click(control);
    expect(change).toHaveBeenCalledWith(false);
  });

  it('Table keeps the selection on the same rows when a row comes in on top', async () => {
    const select = vi.fn();
    const user = userEvent.setup();
    const view = render(Table, { label: 'Runs', columns: ['Run'], rows: [['one'], ['two']], keys: ['a', 'b'], selected: ['b'], onselect: select });
    const marks = () => screen.getAllByRole('row').slice(1).map(row => `${row.textContent?.trim()}:${row.getAttribute('aria-selected')}`);
    expect(marks()).toEqual(['one:false', 'two:true']);
    const second = screen.getAllByRole('row')[2];
    await view.rerender({ rows: [['zero'], ['one'], ['two']], keys: ['z', 'a', 'b'] });
    expect(marks()).toEqual(['zero:false', 'one:false', 'two:true']);
    expect(screen.getAllByRole('row')[3]).toBe(second);
    await user.click(screen.getByRole('checkbox', { name: 'Select one' }));
    expect(select).toHaveBeenLastCalledWith(['b', 'a']);
    await user.click(screen.getByRole('checkbox', { name: 'Select all' }));
    expect(select).toHaveBeenLastCalledWith(['z', 'a', 'b']);
  });

  it('Status says where a step stands in place of the word of its state, in the same pill', () => {
    render(Status, { state: 'failed', label: 'After 2b tests.md', live: 'off', class: 'max-w-full' });
    const pill = screen.getByRole('status');
    expect(pill).toHaveTextContent('After 2b tests.md');
    expect(pill).not.toHaveTextContent('Failed');
    expect(pill).toHaveAttribute('title', 'After 2b tests.md');
    expect(pill).toHaveClass('text-bad', 'bg-bad/10', 'max-w-full');
    expect(pill.querySelector('use')).toHaveAttribute('href', '#i-x');
  });

  it('Table marks the selected rows', () => {
    render(Table, { label: 'Runs', columns: ['Run'], rows: [['one'], ['two']], keys: ['a', 'b'], selected: ['b'], onselect: vi.fn() });
    expect(screen.getAllByRole('row').slice(1).map(row => row.getAttribute('aria-selected'))).toEqual(['false', 'true']);
  });

  it('Table opens a row from the keyboard when the page draws the cells itself, and shows that it is empty', async () => {
    const open = vi.fn();
    const user = userEvent.setup();
    const view = render(TableHarness, { rows: [['one', 'Done'], ['two', 'Failed']], onrowclick: open });
    expect(screen.getByText('Cell Done')).toBeVisible();
    await user.tab();
    expect(screen.getByRole('button', { name: 'Cell one' })).toHaveFocus();
    await user.keyboard('{Enter}');
    expect(open).toHaveBeenCalledWith(0);
    await view.rerender({ rows: [] });
    expect(screen.getByRole('status')).toHaveTextContent('Nothing here');
  });

  it('Field names its unit and exposes its error', () => {
    render(Field, { id: 'timeout', label: 'Timeout', unit: 'seconds', error: 'Required' });
    const input = screen.getByRole('textbox', { name: 'Timeout' });
    expect(input).toHaveAttribute('aria-invalid', 'true');
    expect(input).toHaveAccessibleDescription('seconds Required');
  });

  it('Table selects all and opens a row', async () => {
    const select = vi.fn(), open = vi.fn();
    const user = userEvent.setup();
    render(Table, { label: 'Runs', columns: ['Run'], rows: [['one'], ['two']], keys: ['a', 'b'], selected: [], onselect: select, onrowclick: open });
    await user.click(screen.getByRole('checkbox', { name: 'Select all' }));
    expect(select).toHaveBeenCalledWith(['a', 'b']);
    await user.click(screen.getByRole('button', { name: 'one' }));
    expect(open).toHaveBeenCalledWith(0);
  });

  it('traps the keyboard in a drawer', async () => {
    const user = userEvent.setup();
    render(Drawer, { open: true, title: 'Details' });
    await user.tab();
    expect(screen.getByRole('button', { name: 'Close' })).toHaveFocus();
    await user.tab();
    expect(screen.getByRole('button', { name: 'Close' })).toHaveFocus();
  });

  it('Table announces loading, error and empty states', async () => {
    const view = render(Table, { label: 'Runs', loading: true });
    expect(screen.getByRole('status')).toHaveAttribute('aria-busy', 'true');
    await view.rerender({ loading: false, error: 'Could not load' });
    expect(screen.getByRole('alert')).toHaveTextContent('Could not load');
    await view.rerender({ error: '' });
    expect(screen.getByRole('status')).toHaveTextContent('No items');
  });

  it('Breadcrumb exposes a parent link and current page', () => {
    render(Breadcrumb, { items: [{ label: 'Runs', href: '#runs' }], current: 'Run' });
    expect(screen.getByRole('navigation', { name: 'Breadcrumb' })).toContainElement(screen.getByRole('link', { name: 'Back to Runs' }));
    expect(screen.getByRole('link', { name: 'Back to Runs' })).toHaveClass('max-tab:min-h-11', 'max-tab:min-w-11');
    expect(screen.getByText('Run')).toHaveAttribute('aria-current', 'page');
  });

  it('Button invokes its action and exposes the disabled state', async () => {
    const action = vi.fn();
    const user = userEvent.setup();
    const view = render(Button, { label: 'Save', onclick: action });
    await user.click(screen.getByRole('button', { name: 'Save' }));
    expect(action).toHaveBeenCalledOnce();
    await view.rerender({ disabled: true });
    await user.click(screen.getByRole('button', { name: 'Save' }));
    expect(action).toHaveBeenCalledOnce();
  });

  it('IconButton has an accessible name and handles activation', async () => {
    const action = vi.fn();
    render(IconButton, { label: 'Search', icon: 'search', onclick: action });
    await userEvent.setup().click(screen.getByRole('button', { name: 'Search' }));
    expect(action).toHaveBeenCalledOnce();
  });

  it('Switch offers the other state and names what locks it', async () => {
    const change = vi.fn();
    const view = render(Switch, { label: 'Read only', checked: true, onchange: change });
    await userEvent.setup().click(screen.getByRole('switch', { name: 'Read only' }));
    expect(change).toHaveBeenCalledWith(false);
    await view.rerender({ disabled: true, title: 'Set by VARIABLE' });
    expect(screen.getByRole('switch')).toBeDisabled();
    expect(screen.getByRole('switch')).toHaveAttribute('title', 'Set by VARIABLE');
  });

  it('Dialog takes the focus and gives it back; the one on top alone answers Escape', async () => {
    const user = userEvent.setup();
    const closeFirst = vi.fn(), closeSecond = vi.fn();
    const opener = document.createElement('button');
    document.body.append(opener);
    opener.focus();
    const first = render(Dialog, { title: 'First?', onclose: closeFirst });
    expect(screen.getByRole('alertdialog', { name: 'First?' })).toHaveFocus();
    const second = render(Dialog, { title: 'Second?', onclose: closeSecond });
    await user.keyboard('{Escape}');
    expect(closeSecond).toHaveBeenCalledOnce();
    second.unmount();
    await waitFor(() => expect(screen.getByRole('alertdialog', { name: 'First?' })).toHaveFocus());
    await user.keyboard('{Escape}');
    expect(closeFirst).toHaveBeenCalledOnce();
    first.unmount();
    await waitFor(() => expect(opener).toHaveFocus());
    opener.remove();
  });

  it('Icon is decorative unless it is given a label', async () => {
    const view = render(Icon, { name: 'search' });
    expect(view.container.querySelector('svg')).toHaveAttribute('aria-hidden', 'true');
    await view.rerender({ label: 'Search' });
    expect(screen.getByRole('img', { name: 'Search' })).toBeVisible();
  });

  it('SearchField is a named search box with the magnifier before it', async () => {
    const view = render(SearchField, { label: 'Search by name', placeholder: 'Name', value: 'night' });
    const box = screen.getByRole('searchbox', { name: 'Search by name' });
    expect(box).toHaveValue('night');
    expect(box).toHaveAttribute('placeholder', 'Name');
    expect(box).toHaveClass('input', 'pl-8');
    expect(view.container.querySelector('label > span[class~="pointer-events-none"] use')).toHaveAttribute('href', '#i-search');
  });

  it('IconSprite stays hidden while providing the shared symbols', () => {
    const view = render(IconSprite);
    const sprite = view.container.querySelector('svg');
    expect(sprite).toHaveAttribute('aria-hidden', 'true');
    expect(view.container.querySelector('#i-tonight')).toBeInTheDocument();
  });

  it('Segmented changes selection with arrow keys', async () => {
    const changed = vi.fn();
    render(Segmented, {
      label: 'View',
      value: 'flow',
      options: [{ value: 'flow', label: 'Flow' }, { value: 'list', label: 'List' }],
      onchange: changed
    });
    const flow = screen.getByRole('button', { name: 'Flow' });
    flow.focus();
    await fireEvent.keyDown(flow, { key: 'ArrowRight' });
    expect(changed).toHaveBeenCalledWith('list');
    expect(screen.getByRole('button', { name: 'List' })).toHaveFocus();
  });

  it('Tabs implements End and Home keyboard navigation', async () => {
    const changed = vi.fn();
    render(Tabs, {
      label: 'Step views',
      value: 'log',
      tabs: [{ value: 'log', label: 'Log' }, { value: 'answer', label: 'Answer' }, { value: 'report', label: 'Report' }],
      onchange: changed
    });
    const log = screen.getByRole('tab', { name: 'Log' });
    log.focus();
    await fireEvent.keyDown(log, { key: 'End' });
    expect(changed).toHaveBeenCalledWith('report');
    expect(screen.getByRole('tab', { name: 'Report' })).toHaveFocus();
  });

  it('Chip reports pressed state and offers an accessible remove action', async () => {
    const remove = vi.fn();
    render(Chip, { label: 'Failed', pressed: true, removable: true, onremove: remove });
    expect(screen.getByRole('button', { name: 'Failed' })).toHaveAttribute('aria-pressed', 'true');
    await userEvent.setup().click(screen.getByRole('button', { name: 'Remove Failed' }));
    expect(remove).toHaveBeenCalledOnce();
  });

  it('Status announces live state using the approved vocabulary', () => {
    render(Status, { state: 'waiting', detail: 'retries 04:12' });
    expect(screen.getByRole('status')).toHaveTextContent('Waiting · retries 04:12');
  });

  it('Table exposes its caption, headers and cells', () => {
    render(Table, { label: 'Runs', columns: ['Run', 'State'], rows: [['2026-12-21_2239', 'Done']] });
    const table = screen.getByRole('table', { name: 'Runs' });
    expect(within(table).getByRole('columnheader', { name: 'Run' })).toBeVisible();
    expect(within(table).getByRole('cell', { name: 'Done' })).toBeVisible();
  });

  it('Kv preserves description-list semantics', () => {
    render(Kv, { items: [{ term: 'Harness', description: 'claude' }] });
    expect(screen.getByText('Harness').tagName).toBe('DT');
    expect(screen.getByText('claude').tagName).toBe('DD');
  });

  it('Panel is an accessible named region', () => {
    render(Panel, { label: 'Run summary' });
    expect(screen.getByRole('region', { name: 'Run summary' })).toBeVisible();
  });

  it('Float uses the role supplied by its caller', () => {
    render(Float, { label: 'Actions', role: 'menu' });
    expect(screen.getByRole('menu', { name: 'Actions' })).toBeVisible();
  });

  it('Sheet closes with Escape and identifies itself as modal', async () => {
    const close = vi.fn();
    render(Sheet, { open: true, title: 'Schedule', onclose: close });
    const dialog = screen.getByRole('dialog', { name: 'Schedule' });
    expect(dialog).toHaveAttribute('aria-modal', 'true');
    await fireEvent.keyDown(window, { key: 'Escape' });
    expect(close).toHaveBeenCalledOnce();
  });

  it('Drawer takes its own name, asks before it closes and frames a scrolling body', async () => {
    const close = vi.fn(), ask = vi.fn();
    render(Drawer, { open: true, framed: true, title: 'Edit model', label: 'Edit Local', class: 'mine', id: 'sheet', 'aria-busy': 'true', onclose: close, requestClose: ask });
    const drawer = screen.getByRole('dialog', { name: 'Edit Local' });
    expect(drawer).toHaveAttribute('id', 'sheet');
    expect(drawer).toHaveAttribute('aria-busy', 'true');
    expect(drawer).toHaveAttribute('aria-modal', 'true');
    expect(drawer).toHaveClass('mine', 'flex', 'overflow-hidden');
    expect(drawer).toHaveFocus();
    await fireEvent.keyDown(drawer, { key: 'Escape' });
    await fireEvent.click(screen.getByRole('button', { name: 'Close' }));
    expect(ask).toHaveBeenCalledTimes(2);
    expect(close).not.toHaveBeenCalled();
  });

  it('Drawer docks beside the page without a backdrop or a focus trap and still answers Escape', async () => {
    const close = vi.fn();
    const view = render(Drawer, { open: true, docked: true, label: 'Details of row 7', class: 'logs-details', id: 'panel', 'aria-modal': 'false', onclose: close });
    const panel = screen.getByRole('dialog', { name: 'Details of row 7' });
    expect(panel).toHaveClass('logs-details');
    expect(panel).toHaveAttribute('id', 'panel');
    expect(panel).toHaveAttribute('aria-modal', 'false');
    expect(panel).not.toHaveFocus();
    expect(view.container.querySelector('[aria-hidden="true"]')).toBeNull();
    await fireEvent.keyDown(document.body, { key: 'Escape' });
    expect(close).toHaveBeenCalledOnce();
  });

  it('Dialog can be a plain dialog with a close button, a width and a class', async () => {
    const close = vi.fn();
    const view = render(Dialog, { title: 'Choose the folder', role: 'dialog', closeLabel: 'Close', width: 'max-w-[620px]', class: 'mine', onclose: close });
    const dialog = screen.getByRole('dialog', { name: 'Choose the folder' });
    expect(dialog).toHaveClass('max-w-[620px]');
    expect(dialog).toHaveAttribute('aria-modal', 'true');
    expect(view.container.querySelector('.mine')).toContainElement(dialog);
    await fireEvent.click(screen.getByRole('button', { name: 'Close' }));
    expect(close).toHaveBeenCalledOnce();
    // While it is busy the close button waits, as Escape does.
    await view.rerender({ busy: true });
    await fireEvent.click(screen.getByRole('button', { name: 'Close' }));
    expect(close).toHaveBeenCalledOnce();
  });

  it('Drawer closes with Escape and remains a named dialog', async () => {
    const close = vi.fn();
    render(Drawer, { open: true, title: 'Log details', onclose: close });
    expect(screen.getByRole('dialog', { name: 'Log details' })).toBeVisible();
    await fireEvent.keyDown(window, { key: 'Escape' });
    expect(close).toHaveBeenCalledOnce();
  });

  it('Escape closes only what is on top, a menu before the drawer under it, and the focus goes back to the trigger', async () => {
    const user = userEvent.setup();
    const closeDrawer = vi.fn();
    render(Drawer, { open: true, title: 'Log details', onclose: closeDrawer });
    render(Menu, { label: 'Actions', items: [{ value: 'retry', label: 'Retry' }] });
    const trigger = screen.getByRole('button', { name: 'Actions' });
    await user.click(trigger);
    expect(screen.getByRole('menuitem', { name: 'Retry' })).toHaveFocus();
    await user.keyboard('{Escape}');
    expect(screen.queryByRole('menu')).toBeNull();
    expect(trigger).toHaveFocus();
    expect(closeDrawer).not.toHaveBeenCalled();
    await user.keyboard('{Escape}');
    expect(closeDrawer).toHaveBeenCalledOnce();
  });

  it('Popover and the list of time zones close with Escape and give the focus back', async () => {
    const user = userEvent.setup();
    render(Popover, { label: 'About', title: 'About this', text: 'Words' });
    const about = screen.getByRole('button', { name: 'About' });
    await user.click(about);
    expect(screen.getByRole('dialog', { name: 'About this' })).toBeVisible();
    await user.keyboard('{Escape}');
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(about).toHaveFocus();

    render(TimeZone, { id: 'tz-esc', mode: 'display', value: 'UTC', deviceZone: 'UTC', zones: ['UTC'] });
    const zone = document.querySelector<HTMLDetailsElement>('[data-tz]')!;
    await user.click(zone.querySelector('summary')!);
    expect(zone.open).toBe(true);
    zone.querySelector('select')!.focus();
    await user.keyboard('{Escape}');
    expect(zone.open).toBe(false);
    expect(zone.querySelector('summary')).toHaveFocus();
  });

  it('Escape closes the list of time zones that holds the focus when another layer is on top, and leaves the focus in a field elsewhere', async () => {
    const user = userEvent.setup();
    render(TimeZone, { id: 'tz-under', mode: 'display', value: 'UTC', deviceZone: 'UTC', zones: ['UTC'] });
    const zone = document.querySelector<HTMLDetailsElement>('[data-tz]')!;
    await user.click(zone.querySelector('summary')!);
    render(Popover, { label: 'About', title: 'About this', text: 'Words' });
    await user.click(screen.getByRole('button', { name: 'About' }));
    zone.querySelector('select')!.focus();
    await user.keyboard('{Escape}');
    expect(zone.open).toBe(false);
    expect(zone.querySelector('summary')).toHaveFocus();
    expect(screen.getByRole('dialog', { name: 'About this' })).toBeVisible();

    const field = document.body.appendChild(document.createElement('input'));
    field.focus();
    await user.keyboard('{Escape}');
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(field).toHaveFocus();
    field.remove();
  });

  it('Menu supports arrow navigation and Enter selection', async () => {
    const select = vi.fn();
    const user = userEvent.setup();
    render(Menu, {
      label: 'Actions',
      items: [{ value: 'retry', label: 'Retry' }, { value: 'cancel', label: 'Cancel' }],
      onselect: select
    });
    await user.click(screen.getByRole('button', { name: 'Actions' }));
    const retry = screen.getByRole('menuitem', { name: 'Retry' });
    expect(retry).toHaveFocus();
    await user.keyboard('{ArrowDown}{Enter}');
    expect(select).toHaveBeenCalledWith('cancel');
  });

  it('Menu ignores navigation keys when every item is disabled', async () => {
    const user = userEvent.setup();
    render(Menu, {
      label: 'Run again',
      items: [{ value: 'all', label: 'All prompts', disabled: true }]
    });
    await user.click(screen.getByRole('button', { name: 'Run again' }));
    await user.keyboard('{ArrowDown}{ArrowUp}{Home}{End}');
    expect(screen.getByRole('menu', { name: 'Run again' })).toBeVisible();
  });

  it('Menu behind three dots holds icons, links and a disabled entry with its reason', async () => {
    render(Menu, {
      label: 'More actions', dots: true,
      items: [
        { value: 'retry', label: 'Retry', icon: 'retry' },
        { href: '#activity', label: 'Open in Activity', icon: 'logs' },
        { href: '#prompts/add', label: 'Run again', disabled: true, reason: 'Prompts removed after 7 days.' }
      ]
    });
    const trigger = screen.getByRole('button', { name: 'More actions' });
    expect(trigger).toHaveAttribute('title', 'More actions');
    expect(trigger).toHaveClass('btn-icon');
    expect(trigger).toHaveTextContent('');
    expect(trigger.querySelector('svg')).toHaveClass('rotate-90');
    expect(trigger.querySelector('use')).toHaveAttribute('href', '#i-more');

    await userEvent.setup().click(trigger);
    const [retry, logs, again] = screen.getAllByRole('menuitem');
    expect(retry.querySelector('use')).toHaveAttribute('href', '#i-retry');
    expect(logs.tagName).toBe('A');
    expect(logs).toHaveAttribute('href', '#activity');
    expect(again.tagName).toBe('BUTTON');
    expect(again).toBeDisabled();
    expect(again).toHaveAttribute('title', 'Prompts removed after 7 days.');
    for (const item of [retry, logs, again]) expect(item).toHaveClass('max-tab:min-h-11');
    expect(screen.getByRole('menu', { name: 'More actions' })).toHaveClass('right-0', 'max-w-[calc(100vw-1.5rem)]');
  });

  it('Menu closes on a click outside, when the focus leaves it, and on Escape with the focus back on its trigger', async () => {
    const select = vi.fn();
    const user = userEvent.setup();
    render(Menu, { label: 'Actions', items: [{ value: 'retry', label: 'Retry' }], onselect: select });
    const trigger = screen.getByRole('button', { name: 'Actions' });
    const outside = document.body.appendChild(document.createElement('button'));

    await user.click(trigger);
    await user.click(outside);
    expect(screen.queryByRole('menu')).toBeNull();

    await user.click(trigger);
    expect(screen.getByRole('menuitem', { name: 'Retry' })).toHaveFocus();
    await user.tab();
    await waitFor(() => expect(screen.queryByRole('menu')).toBeNull());

    await user.click(trigger);
    await user.keyboard('{Escape}');
    expect(screen.queryByRole('menu')).toBeNull();
    expect(trigger).toHaveFocus();

    await user.click(trigger);
    await user.click(screen.getByRole('menuitem', { name: 'Retry' }));
    expect(select).toHaveBeenCalledWith('retry');
    expect(trigger).toHaveFocus();
    outside.remove();
  });

  it('Popover tracks expanded state and closes with Escape', async () => {
    const user = userEvent.setup();
    render(Popover, { label: 'About retries', title: 'Retries', text: 'Ordinary failures may retry.' });
    const trigger = screen.getByRole('button', { name: 'About retries' });
    expect(trigger).toHaveAttribute('aria-expanded', 'false');
    await user.click(trigger);
    expect(trigger).toHaveAttribute('aria-expanded', 'true');
    expect(screen.getByRole('dialog', { name: 'Retries' })).toBeVisible();
    await user.keyboard('{Escape}');
    expect(trigger).toHaveAttribute('aria-expanded', 'false');
  });

  it('TimeZone labels its control and reports a differing rule zone', async () => {
    const changed = vi.fn();
    const user = userEvent.setup();
    render(TimeZone, {
      id: 'tz-test', mode: 'rule', time: '08:30', value: 'Asia/Jerusalem',
      deviceZone: 'UTC', zones: ['UTC', 'Asia/Jerusalem'], onchange: changed
    });
    const control = screen.getByLabelText('Time zone', { selector: 'summary' });
    expect(control.querySelector('use')).toHaveAttribute('href', '#i-globe');
    expect(control).toHaveTextContent('Asia/Jerusalem');
    await user.click(control);
    expect(screen.getByText('Asia/Jerusalem', { selector: '[data-tz-diff]' })).toBeVisible();
    await user.selectOptions(screen.getByRole('combobox', { name: 'Time zone' }), 'UTC');
    expect(changed).toHaveBeenCalledWith('UTC');
  });

  it('TimeZone is the globe alone where the times of a page are shown', () => {
    render(TimeZone, { id: 'tz-test', mode: 'display', value: 'UTC', deviceZone: 'UTC', zones: ['UTC'] });
    const control = screen.getByLabelText('Time zone', { selector: 'summary' });
    expect(control.querySelector('use')).toHaveAttribute('href', '#i-globe');
    expect(control).toHaveTextContent('');
    expect(control).toHaveClass('size-7');
  });

  it('Field connects its label and help text to the input', () => {
    render(Field, { id: 'model', label: 'Model', value: 'qwen', help: 'The report model name.' });
    const input = screen.getByRole('textbox', { name: 'Model' });
    expect(input).toHaveAccessibleDescription('The report model name.');
  });

  it('Empty announces the empty state without taking focus', () => {
    render(Empty, { title: 'No runs yet', description: 'Start a run when you are ready.' });
    expect(screen.getByRole('status')).toHaveTextContent('No runs yet');
    expect(screen.getByRole('status')).not.toHaveAttribute('tabindex');
  });

});
