// sql.js is vendored as UMD. Vite's production transform exposes its CommonJS
// default while keeping the runtime and wasm entirely on this origin.
// @ts-expect-error The vendored distribution has no TypeScript declaration.
import initSqlJs from '../../../vendor/sqljs-1.17.0/sql-wasm.js';

export default initSqlJs;
