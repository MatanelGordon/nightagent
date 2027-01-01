import {cleanup, render, screen, within} from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import {afterEach, describe, expect, it, vi} from 'vitest';
import TimeBar from '../../logs/page/TimeBar.svelte';
import NewSchedulePage from '../../pages/schedules/NewSchedulePage.svelte';
import HoursForm from '../../pages/settings/HoursForm.svelte';

// SE-08: Working hours, Schedules and Activity choose the time zone with one control.
const capabilities = {
  enabled: true,
  scripts_enabled: true,
  service_timezone: 'UTC',
  default_time: '09:00',
  scan_issues: [],
};
const schedule = {
  days: ['mon'],
  start: '17:00',
  stop_after: '07:30',
  timezone: 'Europe/Berlin',
  windows: [] as string[],
};
const range = {
  from: 0,
  to: 86_400_000,
  app: true,
  ui: true,
  allSteps: true,
  steps: [],
  zone: 'Europe/Berlin',
  preset: 'week',
};

const places: Record<string, {mount: () => Promise<unknown>; label: boolean}> = {
  'Working hours': {mount: async () => render(HoursForm, {schedule, onset: vi.fn()}), label: false},
  Schedules: {
    mount: async () => {
      location.hash = '#schedules/new';
      vi.stubGlobal(
        'fetch',
        vi.fn(async (input: RequestInfo | URL) =>
          String(input).includes('/api/schedules?')
            ? Response.json({capabilities, items: [], next_cursor: ''})
            : Response.json({occurrences: [], warnings: []}),
        ),
      );
      render(NewSchedulePage);
      await screen.findByLabelText('Name');
    },
    label: true,
  },
  Activity: {
    mount: async () =>
      render(TimeBar, {
        value: range,
        onchange: vi.fn(),
      }),
    label: true,
  },
};

/** What a person meets in the control: its parts by role and name, and whether the list has a visible label. */
function shape(root: HTMLElement) {
  const inside = within(root);
  const list = inside.getByRole('combobox', {name: 'Time zone', hidden: true});
  return {
    opener: root.querySelector('summary')!.getAttribute('aria-label'),
    search: inside.getByRole('searchbox', {name: 'Search time zones', hidden: true}).tagName,
    list: list.tagName,
    label: !!root.querySelector(`label[for="${list.id}"]`),
    options: inside.getAllByRole('option', {hidden: true}).map((option) => option.textContent),
  };
}

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  location.hash = '';
});

describe('the time-zone control', () => {
  it.each(Object.keys(places))('is the shared searchable list in %s', async (name) => {
    await places[name].mount();
    const roots = [...document.querySelectorAll<HTMLElement>('[data-tz]')];
    expect(roots).toHaveLength(1);
    const found = shape(roots[0]);
    expect(found).toMatchObject({
      opener: 'Time zone',
      search: 'INPUT',
      list: 'SELECT',
      label: places[name].label,
    });
    for (const zone of ['UTC', 'Europe/Berlin', 'Asia/Tokyo'])
      expect(found.options).toContain(zone);
    // One list in all three: each zone once, in order.
    expect(found.options).toEqual([...new Set(found.options)].sort());
  });

  it('saves the zone of the hours that was found by typing and taken with Enter', async () => {
    const user = userEvent.setup();
    const onset = vi.fn();
    render(HoursForm, {schedule, onset});
    await user.click(screen.getByLabelText('Time zone', {selector: 'summary'}));
    await user.type(screen.getByRole('searchbox', {name: 'Search time zones'}), 'tokyo{Enter}');
    expect(onset.mock.calls).toEqual([['schedule.timezone', 'Asia/Tokyo']]);
  });

  it('shows a saved zone the browser does not list, so it can be kept', () => {
    render(HoursForm, {schedule: {...schedule, timezone: 'Mars/Olympus'}, onset: vi.fn()});
    expect(screen.getByLabelText('Time zone', {selector: 'select'})).toHaveValue('Mars/Olympus');
  });
});
