import { mount } from 'svelte';
import App from './App.svelte';
import './app.css';
import { matchBrowserFrame } from './lib/theme';
import { startInterface } from './lib/interface';
import { leaveSheepEntry } from './lib/sheep-entry';

const target = document.getElementById('app');
if (!target) throw new Error('NightAgent UI mount point is missing');
const root = target;

matchBrowserFrame();
leaveSheepEntry();
void startInterface(
  () => { mount(App, { target: root }); },
  () => import('./moon/main').then(({ mountMoon }) => () => mountMoon(root))
);
