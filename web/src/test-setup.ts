import '@testing-library/jest-dom/vitest';

// App fetches every other page once the first one shows. In a test that would compile the whole app during the first
// waits of a file. A browser that saves data fetches only the page that is opened, so every test runs in one;
// page-view.test.ts brings its own browser and proves the fetching ahead.
Object.defineProperty(window.navigator, 'connection', { configurable: true, value: { saveData: true } });

globalThis.ResizeObserver ??= class {
  observe() {}
  unobserve() {}
  disconnect() {}
} as unknown as typeof ResizeObserver;
