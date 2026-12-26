import wasmURL from '../../../vendor/sqljs-1.17.0/sql-wasm.wasm?url';
import { createWorkerEngine, Refusal, type SQLModule } from '../engine/worker-engine';
import initSqlJs from '../engine/sql-js';
import { MEMORY } from '../engine/worker-schema';
import type { WorkerRequest, WorkerResponse } from '../engine/types';

type WorkerScope = {
  onmessage: ((event: MessageEvent<WorkerRequest>) => void) | null;
  postMessage(message: WorkerResponse): void;
};

type InitSqlJs = (options: {
  useOldExtensionFunctions: boolean;
  instantiateWasm(imports: WebAssembly.Imports, done: (instance: WebAssembly.Instance, module: WebAssembly.Module) => void): object;
}) => Promise<SQLModule>;

const scope = self as unknown as WorkerScope;

let wasmMemory: WebAssembly.Memory | null = null;
const ready = new Promise<ReturnType<typeof createWorkerEngine>>((resolve, reject) => {
  const failed = (error: unknown) => reject(new Error(`SQLite could not be loaded: ${(error as Error)?.message || error}`));
  (initSqlJs as InitSqlJs)({
    useOldExtensionFunctions: false,
    instantiateWasm(imports, done) {
      WebAssembly.instantiateStreaming(fetch(wasmURL), imports).then(({ instance, module }) => {
        wasmMemory = Object.values(instance.exports).find(value => value instanceof WebAssembly.Memory) as WebAssembly.Memory | undefined || null;
        done(instance, module);
      }).catch(failed);
      return {};
    }
  }).then(sqlite => resolve(createWorkerEngine(sqlite, { wasmMemory })), failed);
});
void ready.catch(() => undefined);

scope.onmessage = async ({ data: { call, action, input } }) => {
  try {
    const engine = await ready;
    scope.postMessage({ call, value: await engine.act(action, input || {}) });
  } catch (error) {
    const message = String((error as Error)?.message ?? error);
    scope.postMessage({ call, error: message, kind: error instanceof Refusal ? 'refused' : MEMORY.test(message) ? 'memory' : 'sql' });
  }
};
