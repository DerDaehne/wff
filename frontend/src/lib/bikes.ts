import { apiFetch } from './api';

/** A rider's bike; distance_km and chain_due_km are derived from its rides on every read, so never drift. */
export interface Bike {
	id: number;
	name: string;
	active: boolean;
	retired_at: string | null;
	distance_km: number;
	chain_interval_km: number;
	/** Km left before the chain reminder fires; negative once the interval is exceeded. */
	chain_due_km: number;
	/** Plain totals for the per-bike comparison; no "faster bike" score, as speed depends on route and wind. */
	ride_count: number;
	moving_seconds: number;
	elevation_gain_meters: number;
	/** 0 (not null) when there's no moving time yet — nothing to divide by. */
	avg_speed_kmh: number;
}

export async function listBikes(): Promise<Bike[]> {
	const res = await apiFetch('/api/bikes');
	const data = await res.json();
	return data ?? [];
}

export async function createBike(name: string): Promise<Bike[]> {
	const res = await apiFetch('/api/bikes', {
		method: 'POST',
		headers: { 'content-type': 'application/json' },
		body: JSON.stringify({ name })
	});
	return res.json();
}

export async function updateBike(
	id: number,
	patch: { name?: string; chain_interval_km?: number; retired?: boolean }
): Promise<Bike[]> {
	const res = await apiFetch(`/api/bikes/${id}`, {
		method: 'PATCH',
		headers: { 'content-type': 'application/json' },
		body: JSON.stringify(patch)
	});
	return res.json();
}

export async function activateBike(id: number): Promise<Bike[]> {
	const res = await apiFetch(`/api/bikes/${id}/activate`, { method: 'POST' });
	return res.json();
}

export async function markChainReplaced(id: number): Promise<Bike[]> {
	const res = await apiFetch(`/api/bikes/${id}/chain-replaced`, { method: 'POST' });
	return res.json();
}
