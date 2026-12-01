import { apiFetch } from './api';

export interface Settings {
	ftp_watts: number | null;
	lthr_bpm: number | null;
	/** Optional: turns climbing speed into a rough power figure. */
	weight_kg: number | null;
	/** Which figure the rider wants to see first; null = default order. */
	primary_metric: string | null;
	/** For the energy estimate only; a birth year, unlike an age, doesn't go stale. */
	birth_year: number | null;
	/** 'male' | 'female': the Keytel formula publishes exactly those two coefficient sets. */
	sex: string | null;
	/** Shares the relative training trend with every other opted-in rider; null means false server-side. */
	compare_opt_in: boolean | null;
}

/** A threshold derived from the rider's own rides, with the ride it came from so the number is traceable. */
export interface Estimate {
	value: number;
	best_20min: number;
	activity_id: number;
	ridden_at: string;
}

export interface Estimates {
	ftp_watts: Estimate | null;
	lthr_bpm: Estimate | null;
}

/** What the app can't tell yet and the ride that would change it: an instruction, not a missing value. */
export interface Gap {
	key: string;
	unlocks: string;
	instruction: string;
}

/** The hardest pulse any ride has recorded, with its ride: an observation, not a measured maximum. */
export interface ObservedMaxHR {
	bpm: number;
	activity_id: number;
	ridden_at: string;
}

export interface SettingsResponse extends Settings {
	username: string;
	display_name: string;
	estimates: Estimates;
	gaps: Gap[];
	observed_max_hr: ObservedMaxHR | null;
}

export async function getSettings(): Promise<SettingsResponse> {
	const res = await apiFetch('/api/me/settings');
	const data = await res.json();
	return {
		...data,
		estimates: data.estimates ?? { ftp_watts: null, lthr_bpm: null },
		gaps: data.gaps ?? []
	};
}

export async function updateSettings(patch: Partial<Settings>): Promise<Settings> {
	const res = await apiFetch('/api/me/settings', {
		method: 'PATCH',
		headers: { 'content-type': 'application/json' },
		body: JSON.stringify(patch)
	});
	return res.json();
}
