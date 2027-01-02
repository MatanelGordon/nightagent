import { describe, expect, it, vi } from 'vitest';
import { chosenInterface, interfaceAddress, interfaceKey, mountedInterface, rememberInterface, showInterface, storedInterface, switchInterface } from './index';

describe('chosenInterface', () => {
  it('is classic with nothing said', () => {
    expect(chosenInterface('', null)).toBe('classic');
  });

  it('follows the stored choice', () => {
    expect(chosenInterface('', 'moon')).toBe('moon');
    expect(chosenInterface('', 'classic')).toBe('classic');
  });

  it('lets ?ui= win over the stored choice for that visit', () => {
    expect(chosenInterface('?ui=moon', 'classic')).toBe('moon');
    expect(chosenInterface('?ui=classic', 'moon')).toBe('classic');
    expect(chosenInterface('?page=x&ui=moon', null)).toBe('moon');
  });

  it('falls back to classic for an unknown value', () => {
    expect(chosenInterface('?ui=sheep', null)).toBe('classic');
    expect(chosenInterface('?ui=', 'moon')).toBe('moon');
    expect(chosenInterface('', 'sheep')).toBe('classic');
    expect(chosenInterface('?ui=MOON', null)).toBe('classic');
  });
});

describe('storage', () => {
  const browserWith = (local: Partial<Storage>) => ({ localStorage: local }) as unknown as Window;

  it('reads and writes the key', () => {
    const data = new Map<string, string>();
    const browser = browserWith({ getItem: (k) => data.get(k) ?? null, setItem: (k, v) => void data.set(k, v) });
    expect(storedInterface(browser)).toBeNull();
    rememberInterface('moon', browser);
    expect(data.get(interfaceKey)).toBe('moon');
    expect(storedInterface(browser)).toBe('moon');
  });

  it('uses the real window by default', () => {
    window.localStorage.clear();
    rememberInterface('moon');
    expect(window.localStorage.getItem(interfaceKey)).toBe('moon');
    expect(storedInterface()).toBe('moon');
    window.localStorage.clear();
  });

  it('gives null and no error when storage is refused', () => {
    const refused = browserWith({
      getItem: () => {
        throw new DOMException('no', 'SecurityError');
      },
      setItem: () => {
        throw new DOMException('no', 'QuotaExceededError');
      }
    });
    expect(storedInterface(refused)).toBeNull();
    expect(() => rememberInterface('moon', refused)).not.toThrow();
  });

  it('gives null when there is no storage object at all', () => {
    const none = {
      get localStorage(): Storage {
        throw new DOMException('no', 'SecurityError');
      }
    } as unknown as Window;
    expect(storedInterface(none)).toBeNull();
    expect(() => rememberInterface('classic', none)).not.toThrow();
  });
});

describe('interfaceAddress', () => {
  it('drops ui, page and tab for classic and keeps the rest', () => {
    expect(interfaceAddress('classic', { pathname: '/app/', search: '?ui=moon&page=runs&tab=2&x=1', hash: '#settings' })).toBe('/app/?x=1#settings');
    expect(interfaceAddress('classic', { pathname: '/', search: '?ui=moon', hash: '' })).toBe('/');
  });

  it('turns #reports into #runs for classic only', () => {
    expect(interfaceAddress('classic', { pathname: '/', search: '', hash: '#reports' })).toBe('/#runs');
    expect(interfaceAddress('classic', { pathname: '/', search: '', hash: '#reports/abc' })).toBe('/#runs/abc');
    expect(interfaceAddress('classic', { pathname: '/', search: '', hash: '#reportsx' })).toBe('/#reportsx');
    expect(interfaceAddress('moon', { pathname: '/', search: '', hash: '#reports' })).toBe('/?ui=moon#reports');
  });

  it('sets ui=moon for Moon, once, and keeps the hash and other parameters', () => {
    expect(interfaceAddress('moon', { pathname: '/', search: '', hash: '#prompts' })).toBe('/?ui=moon#prompts');
    expect(interfaceAddress('moon', { pathname: '/', search: '?ui=classic&a=b', hash: '' })).toBe('/?ui=moon&a=b');
    expect(interfaceAddress('moon', { pathname: '/', search: '?ui=moon', hash: '' })).toBe('/?ui=moon');
  });
});

describe('switchInterface', () => {
  // A window that writes down what happens to it. Its events are real, its page never goes by itself.
  function fakeWindow(search = '?ui=classic', hash = '#prompts') {
    const order: string[] = [];
    const browser = Object.assign(new EventTarget(), {
      localStorage: { setItem: (k: string, v: string) => order.push(`set ${k}=${v}`) },
      location: { pathname: '/', search, hash, reload: () => { order.push('reload'); }, assign: vi.fn((to: string) => { order.push(`go ${to}`); browser.dispatchEvent(new Event('beforeunload')); }) }
    });
    return { browser: browser as unknown as Window, order, send: (name: string) => browser.dispatchEvent(new Event(name)) };
  }

  it('loads the other address, and remembers the choice when the page goes', () => {
    const { browser, order, send } = fakeWindow();
    switchInterface('moon', browser);
    expect(order).toEqual(['go /?ui=moon#prompts']);
    send('pagehide');
    expect(order).toEqual(['go /?ui=moon#prompts', `set ${interfaceKey}=moon`]);
    send('pagehide'); // the page came back from the cache of the browser and goes again
    expect(order).toHaveLength(2);
  });

  it('loads the page again when the address is the same already, as after a Moon mode that could not load', () => {
    const { browser, order, send } = fakeWindow('?ui=moon', '#settings/appearance');
    switchInterface('moon', browser);
    expect(order).toEqual(['reload']);
    send('pagehide');
    expect(order).toEqual(['reload', `set ${interfaceKey}=moon`]);
  });

  it('does not remember a cancelled switch, also not when the page goes later for another reason', () => {
    const { browser, order, send } = fakeWindow();
    switchInterface('moon', browser); // the person chose to stay
    send('beforeunload'); // later: a reload, or the tab is closed
    send('pagehide');
    expect(order).toEqual(['go /?ui=moon#prompts']);
  });

  it('remembers only the last of several attempts', () => {
    const { browser, order, send } = fakeWindow();
    switchInterface('moon', browser);
    switchInterface('classic', browser);
    send('pagehide');
    expect(order.filter((entry) => entry.startsWith('set'))).toEqual([`set ${interfaceKey}=classic`]);
  });
});

describe('mountedInterface', () => {
  it('is classic until the page shows Moon mode, whatever is stored', () => {
    rememberInterface('moon');
    expect(mountedInterface()).toBe('classic');
    showInterface('moon');
    expect(mountedInterface()).toBe('moon');
    showInterface('classic');
    window.localStorage.clear();
  });
});
