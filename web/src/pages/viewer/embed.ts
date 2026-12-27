export function stripReportChrome(frame: HTMLIFrameElement) {
  const doc = frame.contentDocument;
  if (!doc) return;
  doc.querySelectorAll('header .nav, header .brand, header .nav-actions, .actions a').forEach((element) => {
    if (element.matches('.actions a') && !['Step details', 'Answer', 'Raw output', 'Rerun this step'].includes(element.textContent?.trim() ?? '')) return;
    element.remove();
  });
}

export function sizeReport(frame: HTMLIFrameElement, enabled = true) {
  let observer: ResizeObserver | undefined;
  function loaded() {
    observer?.disconnect();
    if (!enabled) return;
    const body = frame.contentDocument?.body;
    if (!body) return;
    body.style.minHeight = '0';
    body.style.overflowY = 'hidden';
    const resize = () => { frame.style.height = `${Math.ceil(body.getBoundingClientRect().height) + frame.offsetHeight - frame.clientHeight}px`; };
    resize();
    observer = new ResizeObserver(resize);
    observer.observe(body);
  }
  frame.addEventListener('load', loaded);
  return {
    update(next: boolean) { enabled = next; },
    destroy() { observer?.disconnect(); frame.removeEventListener('load', loaded); }
  };
}
