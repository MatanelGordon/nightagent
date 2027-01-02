import {render, screen} from '@testing-library/svelte';
import {describe, expect, it} from 'vitest';
import {parseHash} from '../lib/router';
import {moreNavigation, primaryNavigation} from './navigation';
import Rail from './Rail.svelte';

describe('the rail', () => {
  // The narrow rail shows icons alone: the tooltip is the only name a mouse user sees.
  it('gives every link its name as a tooltip', () => {
    render(Rail, {route: parseHash('#runs'), online: true});
    for (const label of [
      ...primaryNavigation.map((item) => item.label),
      'Projects',
      'Settings',
      'NightAgent',
    ]) {
      expect(screen.getByRole('link', {name: label})).toHaveAttribute('title', label);
    }
  });

  it.each([
    [undefined, 'Service checking'],
    [true, 'Service online'],
    [false, 'Service offline'],
  ])('names the state of the service on its dot: %s', (online, text) => {
    render(Rail, {route: parseHash('#runs'), online});
    expect(screen.getByText(text).closest('p')).toHaveAttribute('title', text);
  });
});
