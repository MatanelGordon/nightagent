document.querySelector('#greet').addEventListener('click', () => {
  document.querySelector('#out').textContent = 'Hello, ' + document.querySelector('#name').value;
});
