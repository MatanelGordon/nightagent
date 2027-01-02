import EditorWorker from 'monaco-editor/editor/editor.worker?worker';
import type { Monaco } from './sql';

type MonacoWindow = typeof globalThis & {
  MonacoEnvironment?: { getWorker(): Worker };
};

let loading: Promise<Monaco> | undefined;
let editorWorker: Worker | undefined;

const worker = () => editorWorker ??= new EditorWorker();

export function loadMonaco(): Promise<Monaco> {
  (globalThis as MonacoWindow).MonacoEnvironment ??= {
    getWorker: worker
  };
  worker();
  loading ??= Promise.all([
    import('monaco-editor/features/register.all.js'),
    import('monaco-editor/editor.js')
  ]).then(async ([, module]) => {
    await import('./monaco.css');
    return module as unknown as Monaco;
  });
  return loading;
}
