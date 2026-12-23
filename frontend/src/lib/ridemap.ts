// Loaded on demand: MapLibre is a megabyte, and most looks at a ride never open the map.
import { LngLatBounds, Map, setWorkerUrl } from 'maplibre-gl';
import 'maplibre-gl/dist/maplibre-gl.css';
import maplibreWorkerUrl from 'maplibre-gl/dist/maplibre-gl-worker.mjs?worker&url';

// Vite can't follow MapLibre's runtime worker URL; ?worker (not just ?url) also bundles the worker's imports.
setWorkerUrl(maplibreWorkerUrl);

export function createRideMap(
	container: HTMLElement,
	style: string,
	track: [number, number][]
): Map {
	const map = new Map({
		container,
		style,
		bounds: track.reduce((b, c) => b.extend(c), new LngLatBounds(track[0], track[0])),
		fitBoundsOptions: { padding: 32 }
	});
	// OpenFreeMap's dark style names icons its sprite lacks: draw nothing there, instead of a warning per tile.
	map.setMissingStyleImageResolver((id) => {
		map.addImage(id, { width: 1, height: 1, data: new Uint8Array(4) });
	});
	return map;
}
