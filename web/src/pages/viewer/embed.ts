export function stripReportChrome(frame: HTMLIFrameElement) {
  const doc = frame.contentDocument;
  if (!doc) return;
  doc.querySelectorAll('header .nav, header .brand, header .nav-actions, .actions a').forEach((element) => {
    if (element.matches('.actions a') && !['Step details', 'Answer', 'Raw output', 'Rerun this step'].includes(element.textContent?.trim() ?? '')) return;
    element.remove();
  });
}

// A report from before answers were included has no heading with the id "answer". An empty or unreadable document
// says nothing about its age, and neither does one that is no report (an error text in the frame): a report has
// the heading with the id "what-happened".
export function lacksAnswer(frame: HTMLIFrameElement): boolean {
  try {
    const doc = frame.contentDocument;
    return !!doc?.body && doc.body.childElementCount > 0 && !!doc.getElementById('what-happened') && !doc.getElementById('answer');
  } catch { return false; }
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
