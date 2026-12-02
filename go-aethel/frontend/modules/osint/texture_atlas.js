// STATUS: DIAMANT VGT SUPREME
// Module: frontend/modules/osint/texture_atlas.js
// Purpose: public entry for the OSINT texture atlas. Split mechanically (P12b, every
//   module <500 lines) — the named exports below are unchanged for all existing
//   importers (osint/index.js, texture.js, layers*, osint_watch, geo_renderer).
//   texture_atlas_earth.js   → earth raster + globe draw
//   texture_atlas_borders.js → TopoJSON borders + projected atlas/grid paths

export * from './texture_atlas_earth.js';
export * from './texture_atlas_borders.js';
