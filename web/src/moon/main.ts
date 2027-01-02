// Stub: the slice "shell" replaces this file with the real Moon mode.
export function mountMoon(target: HTMLElement): void {
  const note = document.createElement('p');
  note.append('Moon mode is loading. ');
  const back = document.createElement('a');
  back.href = '?ui=classic';
  back.textContent = 'Back to the classic interface';
  note.append(back);
  target.replaceChildren(note);
}
