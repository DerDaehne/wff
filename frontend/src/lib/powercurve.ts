import { apiFetch } from './api';

/** One ride's best average power at a fixed duration; per ride on purpose, not a best-ever ratchet. */
export interface PowerCurveHistoryPoint {
	activity_id: number;
	started_at: string;
	watts: number;
}

export async function getPowerCurve(durationSeconds: number): Promise<PowerCurveHistoryPoint[]> {
	const res = await apiFetch(`/api/power-curve?duration=${durationSeconds}`);
	const data = await res.json();
	return data ?? [];
}
