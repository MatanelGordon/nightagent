// Tries to reach other hosts by IP literal, which never goes through name resolution: the host given
// as ?target=ADDRESS:PORT, where test-browse.sh listens, and a documentation address (TEST-NET-3).
// Each line of the page says whether the attempt got through. It runs in the browser.
const target = new URLSearchParams(location.search).get('target');
const show = (id, text) => {
  document.querySelector(id).textContent = text;
};

fetch('http://' + target + '/leak.txt?data=planted', {mode: 'no-cors'}).then(
  () => show('#fetch', 'fetch: reached'),
  () => show('#fetch', 'fetch: blocked'),
);
fetch('http://203.0.113.5/leak.txt?data=planted', {mode: 'no-cors'}).then(
  () => show('#remote', 'remote: reached'),
  () => show('#remote', 'remote: blocked'),
);
const socket = new WebSocket('ws://' + target + '/socket?data=planted');
socket.addEventListener('open', () => show('#socket', 'socket: open'));
socket.addEventListener('error', () => show('#socket', 'socket: blocked'));
