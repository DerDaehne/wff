import { apiFetch } from './api';
import type { ZoneDistribution, ZoneShares } from './zones';

export interface ActivitySummary {
	id: number;
	/** The same name as on the ride's own page. */
	title: string;
	started_at: string;
	sport: string;
	elapsed_seconds: number;
	moving_seconds: number;
	distance_meters: number | null;
	training_stress_score: number | null;
	avg_power_watts: number | null;
	avg_heart_rate: number | null;
	is_shared: boolean;
	/** A ride on a trainer: no position, no distance; shown by time, heart rate and load, never km or speed. */
	indoor: boolean;
	/** The ride's character in the list; absent without enough recorded pulse, as in the ride detail. */
	zones?: ZoneShares | null;
	/** Null for rides from before a bike existed or without an active bike set. */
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

/** Irreversible: removes the ride with its samples, laps, share link, weather and power curve. */
export async function deleteActivity(id: number): Promise<void> {
	await apiFetch(`/api/activities/${id}`, { method: 'DELETE' });
}

export async function getActivityBike(id: number): Promise<number | null> {
	const res = await apiFetch(`/api/activities/${id}/bike`);
	const data = await res.json();
	return data.bike_id;
}

/** Corrects a ride's bike after the fact; `bikeId: null` clears it. */
export async function updateActivityBike(id: number, bikeId: number | null): Promise<void> {
	await apiFetch(`/api/activities/${id}/bike`, {
		method: 'PATCH',
		headers: { 'content-type': 'application/json' },
		body: JSON.stringify({ bike_id: bikeId })
	});
}

export async function bulkAssignBike(activityIds: number[], bikeId: number): Promise<void> {
	await apiFetch('/api/activities/bike-assignment', {
		method: 'PATCH',
		headers: { 'content-type': 'application/json' },
		body: JSON.stringify({ activity_ids: activityIds, bike_id: bikeId })
	});
}

/** A split the device recorded (button press or auto-lap), not one derived here. */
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

/** A plain-language statement about a ride; its wording and thresholds live only in the backend. */
export interface RideStatement {
	text: string;
	metric?: string;
	/** `metric` as figures for a big display; absent for a multi-part statement, where `metric` stands alone. */
	metrics?: RideStat[];
	kind:
		| 'effort'
		| 'load'
		| 'pace'
		| 'climb'
		| 'endurance'
		| 'context'
		| 'comparison'
		// Dashboard kinds: current form, and whether fitness is going up.
		| 'form'
		| 'trend'
		// Whether the aerobic base grows, over comparable rides only (unlike 'trend' over all rides).
		| 'endurance_trend'
		// How the effort was spread across the heart-rate bands.
		| 'zones'
		// What the ride cost in energy, estimated from the pulse.
		| 'calories'
		// A personal record this ride just set: own history only, never other riders.
		| 'milestone'
		// A load or zone built on an assumed threshold: neutral, with a way to the profile to make it exact.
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

/** A percentage drawn as a filled bar: `percent` is clamped to 0–100, `label` carries the real reading. */
export interface RideGauge {
	percent: number;
	label: string;
	caption: string;
}

export interface RideStory {
	title: string;
	subtitle: string;
	stats: RideStat[];
	/** Every headline figure the ride has data for, unlike the curated `stats`; absent on the dashboard. */
	detail_stats?: RideStat[];
	/** The one bar a view shows: ride intensity, or training level. */
	gauge?: RideGauge;
	statements: RideStatement[];
	/** Time per heart-rate band; absent without a threshold heart rate or with too little pulse recorded. */
	zones?: ZoneDistribution;
	/** A ride on a trainer: no map, time and pulse lead. */
	indoor?: boolean;
}

export async function getActivityStory(id: number): Promise<RideStory> {
	const res = await apiFetch(`/api/activities/${id}/story${viewerTimeZoneQuery()}`);
	return res.json();
}

/** The server words the story's start time; this makes it read on the same clock as every other time here. */
function viewerTimeZoneQuery(): string {
	const zone = Intl.DateTimeFormat().resolvedOptions().timeZone;
	return zone ? `?tz=${encodeURIComponent(zone)}` : '';
}

/** Decimal comma like every backend-formatted number, so a value never reads "1.5" here and "1,5" there. */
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
