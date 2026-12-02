// STATUS: DIAMANT VGT SUPREME
// Local-only Cesium imagery for every Aethel globe.
//
// Aethel is sovereign and local-first: no CDN, no ArcGIS/CARTO/Bing tile
// server, no Cesium Ion. The Cesium build already ships a complete
// Natural Earth II tileset (vendor/cesium/Assets/Textures/NaturalEarthII,
// levels 0-2, public domain) plus a 2:1 earth day texture in frontend/assets.
// Both are embedded in the binary, so the 3D globe works fully offline.
//
// One location, one spelling: the asset paths and the per-provider grading
// live here and are imported by shadow_globe.js and geo_layer_manager.js.

export const LOCAL_IMAGERY_TILESET = 'Assets/Textures/NaturalEarthII';
export const LOCAL_IMAGERY_SINGLE_TILE = 'assets/earth_day.jpg';
export const LOCAL_IMAGERY_LABEL = 'LOCAL NATURALEARTHII (OFFLINE)';
export const LOCAL_IMAGERY_CREDIT = 'Natural Earth II (public domain) · lokal gebündelt';

// Grading per operator-visible provider key. All of them use the same local
// tileset; only the tone differs, so no provider can reach the network.
const LOCAL_IMAGERY_GRADES = Object.freeze({
  ARCGIS_SATELLITE: { brightness: 0.62, contrast: 1.14, saturation: 0.46, gamma: 0.9 },
  CARTO_DARK: { brightness: 0.44, contrast: 1.24, saturation: 0.24, gamma: 0.82 },
  CARTO_VOYAGER: { brightness: 0.82, contrast: 1.05, saturation: 0.6, gamma: 1.0 },
  CESIUM_ION: { brightness: 0.68, contrast: 1.1, saturation: 0.52, gamma: 0.92 },
  GOOGLE_3D: { brightness: 0.62, contrast: 1.14, saturation: 0.46, gamma: 0.9 },
});

export function localImageryGrade(providerKey) {
  return LOCAL_IMAGERY_GRADES[providerKey] || LOCAL_IMAGERY_GRADES.ARCGIS_SATELLITE;
}

function localURL(C, path) {
  try {
    if (C && typeof C.buildModuleUrl === 'function') return C.buildModuleUrl(path);
  } catch (_) {}
  try {
    return new URL(path, document.baseURI).toString();
  } catch (_) {
    return path;
  }
}

/**
 * Build a Cesium imagery provider backed exclusively by embedded local assets.
 * Returns null when even the local tileset cannot be constructed; callers must
 * keep the globe usable (baseColor + vectors) instead of throwing.
 */
export async function createLocalImageryProvider(C) {
  if (!C) return null;

  if (C.TileMapServiceImageryProvider) {
    try {
      const tmsURL = localURL(C, LOCAL_IMAGERY_TILESET);
      if (typeof C.TileMapServiceImageryProvider.fromUrl === 'function') {
        return await C.TileMapServiceImageryProvider.fromUrl(tmsURL, {
          credit: LOCAL_IMAGERY_CREDIT,
        });
      }
      return new C.TileMapServiceImageryProvider({
        url: tmsURL,
        tilingScheme: new C.GeographicTilingScheme(),
        credit: LOCAL_IMAGERY_CREDIT,
      });
    } catch (error) {
      window.runtime?.LogWarning?.(`[LOCAL_IMAGERY] TMS unavailable: ${String(error)}`);
    }
  }

  if (C.SingleTileImageryProvider) {
    try {
      const tileURL = localURL(C, LOCAL_IMAGERY_SINGLE_TILE);
      const options = {
        rectangle: C.Rectangle?.MAX_VALUE,
        credit: LOCAL_IMAGERY_CREDIT,
      };
      if (typeof C.SingleTileImageryProvider.fromUrl === 'function') {
        return await C.SingleTileImageryProvider.fromUrl(tileURL, options);
      }
      return new C.SingleTileImageryProvider({ url: tileURL, ...options });
    } catch (error) {
      window.runtime?.LogWarning?.(`[LOCAL_IMAGERY] single-tile fallback unavailable: ${String(error)}`);
    }
  }

  window.runtime?.LogWarning?.('[LOCAL_IMAGERY] no local imagery provider available; rendering vectors on base colour');
  return null;
}

const SAME_ORIGIN_TILE_SLUGS = Object.freeze({
  ARCGIS_SATELLITE: 'arcgis_satellite',
  CARTO_DARK: 'carto_dark',
  CARTO_VOYAGER: 'carto_voyager',
  CESIUM_ION: 'cesium_ion',
  GOOGLE_3D: 'google_3d',
});

/**
 * Create a high-resolution basemap imagery provider routed exclusively through
 * Aethel's own Go tile proxy (`/v1/geoint/tiles/...`) so CSP stays strictly
 * same-origin (`'self'`) and offline mode degrades gracefully to Layer 0.
 */
export function createSameOriginHighResProvider(C, providerKey = 'ARCGIS_SATELLITE') {
  if (!C || !C.UrlTemplateImageryProvider) return null;
  const slug = SAME_ORIGIN_TILE_SLUGS[String(providerKey || '')] || 'arcgis_satellite';
  try {
    const provider = new C.UrlTemplateImageryProvider({
      url: `/v1/geoint/tiles/${slug}/{z}/{x}/{y}`,
      tilingScheme: new C.WebMercatorTilingScheme(),
      maximumLevel: 18,
      credit: `${String(providerKey || 'ARCGIS_SATELLITE')} · via Aethel Proxy`,
    });
    if (provider?.errorEvent?.addEventListener) {
      provider.errorEvent.addEventListener(() => {});
    }
    return provider;
  } catch (error) {
    window.runtime?.LogWarning?.(`[LOCAL_IMAGERY] high-res overlay unavailable: ${String(error)}`);
    return null;
  }
}

/** Apply the operator-visible provider grade to a local imagery layer. */
export function styleLocalImageryLayer(layer, providerKey) {
  if (!layer) return null;
  const grade = localImageryGrade(providerKey);
  layer.brightness = grade.brightness;
  layer.contrast = grade.contrast;
  layer.saturation = grade.saturation;
  layer.gamma = grade.gamma;
  return layer;
}
