import { afterEach, describe, expect, it, vi } from 'vitest';
import { availableZones as activityZones } from '../../logs/page/time';
import { zones as scheduleZones } from '../../pages/schedules/api';
import { availableZones } from './zones';

afterEach(() => vi.restoreAllMocks());

describe('availableZones', () => {
  it('lists UTC, the device zone and the zones of the browser once each, sorted', () => {
    const device = Intl.DateTimeFormat().resolvedOptions().timeZone;
    vi.spyOn(Intl, 'supportedValuesOf').mockReturnValue(['Europe/Berlin', 'UTC', 'Asia/Tokyo', 'Europe/Berlin']);
    const zones = availableZones();
    expect(zones).toEqual([...new Set(['UTC', device, 'Europe/Berlin', 'Asia/Tokyo'])].sort());
  });

  it('is the one list of Working hours, Schedules and Activity', () => {
    vi.spyOn(Intl, 'supportedValuesOf').mockReturnValue(['UTC', 'Asia/Tokyo']);
    expect(scheduleZones()).toEqual(availableZones());
    expect(activityZones()).toEqual(availableZones());
    expect(scheduleZones().filter((zone) => zone === 'UTC')).toHaveLength(1);
  });
});
