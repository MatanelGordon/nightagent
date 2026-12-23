console.error('planted console error');
fetch('missing.json').catch(() => {});
