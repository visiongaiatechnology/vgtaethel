// STATUS: DIAMANT VGT SUPREME
// Public VGT Code entry. The former 893-line module is split into cohesive vgt_code_*
// modules (repository 500-line rule). Export surface, DOM ids/classes, API URLs and
// error paths are unchanged; app.js/ui.js keep importing this entry.

export { initVGTCode, openVGTCodeTeam } from './vgt_code_init.js';
export { refreshVGTCode } from './vgt_code_workspace.js';
