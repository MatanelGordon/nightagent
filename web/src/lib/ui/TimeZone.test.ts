import {render, screen} from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import {describe, expect, it, vi} from 'vitest';
import TimeZone from './TimeZone.svelte';

const zones = ['UTC', 'Europe/Berlin', 'Europe/London', 'America/New_York'];
const mount = (props: Record<string, unknown> = {}) => {
  const onchange = vi.fn();
  render(TimeZone, {
    id: 'tz',
    mode: 'rule',
    value: 'Europe/Berlin',
    deviceZone: 'UTC',
    zones,
    onchange,
    ...props,
  });
  return onchange;
};
const names = () => screen.getAllByRole('option').map((option) => option.textContent);

describe('TimeZone', () => {
  it('names the zone of a rule in the name of its control', () => {
    mount();
    expect(screen.getByRole('group').querySelector('summary')).toHaveAccessibleName(
      'Time zone Europe/Berlin',
    );
  });

  it('filters the zones as one types, keeps the chosen one, and takes the first match on Enter', async () => {
    const user = userEvent.setup();
    const onchange = mount();
    await user.click(screen.getByLabelText('Time zone', {selector: 'summary'}));
    const search = screen.getByRole('searchbox', {name: 'Search time zones'});
    await user.type(search, 'new york');
    expect(names()).toEqual(['Europe/Berlin', 'America/New_York']);
    await user.keyboard('{Enter}');
    expect(onchange.mock.calls).toEqual([['America/New_York']]);
    expect(search).toHaveValue('');
    await user.type(search, 'lond');
    await user.selectOptions(screen.getByRole('combobox', {name: 'Time zone'}), 'Europe/London');
    expect(onchange).toHaveBeenLastCalledWith('Europe/London');
  });

  it('says that nothing matches, and takes a name typed in full only where the form allows it', async () => {
    const user = userEvent.setup();
    const onchange = mount({mode: 'display'});
    await user.click(screen.getByLabelText('Time zone', {selector: 'summary'}));
    await user.type(
      screen.getByRole('searchbox', {name: 'Search time zones'}),
      'Etc/GMT+14{Enter}',
    );
    expect(screen.getByRole('status')).toHaveTextContent('No time zone matches.');
    expect(screen.queryByRole('button', {name: 'Use Etc/GMT+14'})).toBeNull();
    expect(onchange).not.toHaveBeenCalled();
  });

  it('takes a typed name the browser does not list in a form that sends it to the server', async () => {
    const user = userEvent.setup();
    const onchange = mount({free: true});
    await user.click(screen.getByLabelText('Time zone', {selector: 'summary'}));
    await user.type(screen.getByRole('searchbox', {name: 'Search time zones'}), 'Etc/GMT+14');
    expect(screen.getByRole('button', {name: 'Use Etc/GMT+14'})).toBeVisible();
    await user.keyboard('{Enter}');
    expect(onchange.mock.calls).toEqual([['Etc/GMT+14']]);
  });
});
