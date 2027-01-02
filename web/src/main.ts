import { mount } from 'svelte';
import App from './App.svelte';
import './app.css';
import { matchBrowserFrame } from './lib/theme';
import { chosenInterface, showInterface, storedInterface } from './lib/interface';

const target = document.getElementById('app');
if (!target) throw new Error('NightAgent UI mount point is missing');
const root = target;

matchBrowserFrame();
if (chosenInterface(window.location.search, storedInterface()) === 'moon') {
  // Moon mode is its own chunk; when it cannot load, the classic interface is still there.
  import('./moon/main').then(
    ({ mountMoon }) => { showInterface('moon'); mountMoon(root); },
    (error: unknown) => {
      console.error('Moon mode could not load; showing the classic interface.', error);
      mount(App, { target: root });
    }
  );
} else {
  mount(App, { target: root });
}
