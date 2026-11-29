import { apiFetch } from './api';
import type { ZoneDistribution, ZoneShares } from './zones';

export interface ActivitySummary {
	id: number;
	started_at: string;
	sport: string;
	elapsed_seconds: number;
	moving_seconds: number;
	distance_meters: number | null;
	training_stress_score: number | null;
	avg_power_watts: number | null;
	avg_heart_rate: number | null;
	/** Whether this ride currently has an active share link (#641/#649). */
	is_shared: boolean;
	/** A ride on a trainer (#1954): no position, no distance. Shown by time,
	 *  heart rate and load, never by km or speed. */
	indoor: boolean;
	/** The ride's character at a glance in the list (#633) — absent without
	 *  enough recorded pulse, same rule as the ride-detail zones. */
	zones?: ZoneShares | null;
	/** Null for rides uploaded before a bike existed, or without an active
	 *  bike set (#637) — the bulk-assignment view (#729) targets exactly
	 *  these. */
	bike_id: number | null;
}

export interface Sample {
	time: string;
	lat: number | null;
	lon: number | null;
	altitude_meters: number | null;
	power_watts: number | null;
	heart_rate: number | null;
}

export async function listActivities(): Promise<ActivitySummary[]> {
	const res = await apiFetch('/api/activities');
	const data = await res.json();
	return data ?? [];
}

export async function getActivitySamples(id: number): Promise<Sample[]> {
	const res = await apiFetch(`/api/activities/${id}/samples`);
	const data = await res.json();
	return data ?? [];
}

/** Removes a ride and everything derived from it — samples, laps, share
 *  link, weather buckets, power-curve points (#701). Irreversible; the
 *  caller is responsible for confirming with the rider first. */
export async function deleteActivity(id: number): Promise<void> {
	await apiFetch(`/api/activities/${id}`, { method: 'DELETE' });
}

/** Which bike (if any) this ride is credited to (#730). */
export async function getActivityBike(id: number): Promise<number | null> {
	const res = await apiFetch(`/api/activities/${id}/bike`);
	const data = await res.json();
	return data.bike_id;
}

/** Corrects a single ride's bike after the fact — `bikeId: null` clears it
 *  (#730). Upload time only ever sets it from the active bike (#637). */
export async function updateActivityBike(id: number, bikeId: number | null): Promise<void> {
	await apiFetch(`/api/activities/${id}/bike`, {
		method: 'PATCH',
		headers: { 'content-type': 'application/json' },
		body: JSON.stringify({ bike_id: bikeId })
	});
}

/** Backfills bike_id on several rides at once — for adopting #637 after
 *  already having rides without a bike (#729). */
export async function bulkAssignBike(activityIds: number[], bikeId: number): Promise<void> {
	await apiFetch('/api/activities/bike-assignment', {
		method: 'PATCH',
		headers: { 'content-type': 'application/json' },
		body: JSON.stringify({ activity_ids: activityIds, bike_id: bikeId })
	});
}

/** A device-recorded round/interval marker (manual button press or
 *  auto-lap) — a split, not something we derive ourselves (#589). */
export interface Lap {
	lap_index: number;
	started_at: string;
	elapsed_seconds: number;
	distance_meters: number | null;
	avg_power_watts: number | null;
	max_power_watts: number | null;
	avg_heart_rate: number | null;
	max_heart_rate: number | null;
	avg_speed_mps: number | null;
	max_speed_mps: number | null;
}

export async function getActivityLaps(id: number): Promise<Lap[]> {
	const res = await apiFetch(`/api/activities/${id}/laps`);
	const data = await res.json();
	return data ?? [];
}

export interface WeatherSummary {
	avg_wind_speed_mps: number | null;
	avg_headwind_mps: number | null;
	avg_temperature_celsius: number | null;
	buckets_enriched: number;
}

export async function getActivityWeather(id: number): Promise<WeatherSummary> {
	const res = await apiFetch(`/api/activities/${id}/weather`);
	return res.json();
}

/** One plain-language statement about a ride, with the number behind it as a
 *  secondary label. Wording and thresholds come from the backend
 *  (internal/analyze/ridestory.go) so they have a single home — see #601. */
export interface RideStatement {
	text: string;
	metric?: string;
	/** The number(s) behind `metric`, structured for a big/bold display
	 *  instead of the pre-formatted string (#651). Absent when the statement
	 *  is a genuine multi-part narrative (e.g. a four-way zone split) that
	 *  doesn't reduce to one or two figures — `metric` is the fallback there. */
	metrics?: RideStat[];
	kind:
		| 'effort'
		| 'load'
		| 'pace'
		| 'climb'
		| 'endurance'
		| 'context'
		| 'comparison'
		// Dashboard kinds (#602): current form, and whether fitness is going up.
		| 'form'
		| 'trend'
		// Whether the aerobic base itself is growing, across comparable rides
		// only (#619) — a different question from 'trend' over all rides.
		| 'endurance_trend'
		// How the effort was spread across the heart-rate bands (#621).
		| 'zones'
		// What the ride cost in energy, estimated from the pulse (#625).
		| 'calories'
		// A personal record this ride just set — own history only, never a
		// comparison with other riders (#636).
		| 'milestone'
		// A load or zone built on an assumed threshold (#1955): neutral, with a
		// way to the profile to make it exact.
		| 'estimate'
		| 'hint_profile'
		| 'hint_history';
}

/** A headline figure, split so the number can be set large and the unit small. */
export interface RideStat {
	value: string;
	unit: string;
	label: string;
}

/** A percentage meant to be drawn as a filled bar. `percent` is clamped to
 *  0–100 for the bar; `label` carries the real, unclamped reading. */
export interface RideGauge {
	percent: number;
	label: string;
	caption: string;
}

export interface RideStory {
	title: string;
	subtitle: string;
	stats: RideStat[];
	/** Every headline-style figure this ride has data for, in a fixed order —
	 *  unlike `stats` above (curated to 2-3 for the narrative hero), this is
	 *  all of them, for the data-dense ride-detail grid. Absent on the
	 *  dashboard's story, which has no single ride to detail. */
	detail_stats?: RideStat[];
	/** The one bar a view shows: ride intensity, or training level (#611). */
	gauge?: RideGauge;
	statements: RideStatement[];
	/** Time per heart-rate band (#621). Absent without a threshold heart rate
	 *  or with too little pulse recorded. */
	zones?: ZoneDistribution;
	/** A ride on a trainer (#1954): no map, time and pulse lead. */
	indoor?: boolean;
}

export async function getActivityStory(id: number): Promise<RideStory> {
	const res = await apiFetch(`/api/activities/${id}/story`);
	return res.json();
}

/** German-locale decimal formatting (comma, not dot) — every number the
 *  backend sends is already formatted this way (internal/analyze's own
 *  `decimal()`); a frontend-computed figure has to match it, or the same
 *  value reads as "1.5" in one place and "1,5" in another for the same
 *  ride. */
export function formatDecimal(value: number, digits: number): string {
	return value.toLocaleString('de-DE', {
		minimumFractionDigits: digits,
		maximumFractionDigits: digits
	});
}

export function formatDistance(meters: number | null): string {
	if (meters === null) return '–';
	return `${formatDecimal(meters / 1000, 1)} km`;
}

export function formatDuration(seconds: number): string {
	const h = Math.floor(seconds / 3600);
	const m = Math.floor((seconds % 3600) / 60);
	return h > 0 ? `${h}:${String(m).padStart(2, '0')} h` : `${m} min`;
}
