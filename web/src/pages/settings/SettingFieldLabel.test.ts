import { render, screen } from '@testing-library/svelte';
import { describe, expect, it } from 'vitest';
import SettingFieldLabel from './SettingFieldLabel.svelte';

describe('setting field labels', () => {
  it('keeps neighbouring rows level with an optional phone-sized info button', () => {
    const plain = render(SettingFieldLabel, { id: 'user-name', label: 'User name' });
    const plainRow = plain.container.firstElementChild;
    expect(plainRow).toHaveClass('min-h-6', 'desk:h-8');
    expect(plainRow).not.toHaveClass('h-11', 'tab:h-8');
    expect(screen.queryByRole('button')).toBeNull();
    plain.unmount();

    const helped = render(SettingFieldLabel, {
      id: 'password', label: 'Password', help: 'Required when the listener is not local.'
    });
    expect(helped.container.firstElementChild).toHaveClass('min-h-6', 'desk:h-8');
    expect(screen.getByRole('button', { name: 'About Password' }).closest('[data-setting-help]')).toHaveClass('[&_button]:size-11', 'tab:[&_button]:size-8');
  });
});
