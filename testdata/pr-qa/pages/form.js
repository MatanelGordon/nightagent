// The planted form of test-browse.sh. It runs in the browser.

document.querySelector('#greet').addEventListener('click', () => {
  document.querySelector('#out').textContent = 'Hello, ' + document.querySelector('#name').value;
});
