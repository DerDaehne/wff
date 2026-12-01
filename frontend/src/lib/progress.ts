import { apiFetch } from './api';
import { formatDecimal, type RideStatement } from './rides';
import type { ZoneDistribution } from './zones';

/** A calendar week of riding: weeks, not rides, as one tailwind evening beats a week of training on speed. */
export interface Week {
	start: string;
	rides: number;
	distance_meters: number;
	moving_seconds: number;
	/** The part of moving_seconds on a trainer: time, but no km. */
	indoor_moving_seconds: number;
	elevation_gain_meters: number;
	/** The week's training load. */
	tss: number;
	/** Over the time ridden outside; null without a ride outside, so the chart shows a gap, not 0 km/h. */
	avg_speed_kmh: number | null;
}

/** Speed or power per 100 heartbeats over the week's comparable rides; weeks without one are absent. */
export interface EnduranceWeek {
	start: string;
	rides: number;
	value: number;
}

export interface EnduranceTrend {
	weeks: EnduranceWeek[];
	from_power: boolean;
	unit: string;
	statements: RideStatement[];
}

export interface Progress {
	weeks: Week[];
	statements: RideStatement[];
	endurance: EnduranceTrend;
	/** Time per heart-rate band over the recent weeks. */
	zones: ZoneDistribution;
	/** Every ride ever uploaded, not just the recent weeks above. */
	lifetime_distance_meters: number;
	/** Consecutive calendar weeks with a ride, counted back from the most recent one. */
	current_streak_weeks: number;
	/** Most of the last four weeks were on a trainer: the weekly view opens on time instead of speed. */
	mostly_indoor: boolean;
}

export async function getProgress(): Promise<Progress> {
	const res = await apiFetch('/api/progress');
	const data = await res.json();
	return {
		weeks: data.weeks ?? [],
		statements: data.statements ?? [],
		zones: {
			zones: data.zones?.zones ?? [],
			total_seconds: data.zones?.total_seconds ?? 0,
			statements: data.zones?.statements ?? [],
			assumed: data.zones?.assumed ?? false
		},
		endurance: {
			weeks: data.endurance?.weeks ?? [],
			from_power: data.endurance?.from_power ?? false,
			unit: data.endurance?.unit ?? '',
			statements: data.endurance?.statements ?? []
		},
		lifetime_distance_meters: data.lifetime_distance_meters ?? 0,
		current_streak_weeks: data.current_streak_weeks ?? 0,
		mostly_indoor: data.mostly_indoor ?? false
	};
}

/** The weekly chart's figures and the profile's preference values in one list, so the two can't drift. */
export const progressMetrics = [
	{
		key: 'avg_speed_kmh' as const,
		setting: 'speed',
		label: 'Tempo',
		format: (v: number) => `${formatDecimal(v, 1)} km/h`
	},
	{
		key: 'distance_meters' as const,
		setting: 'distance',
		label: 'Kilometer',
		format: (v: number) => `${Math.round(v / 1000)} km`
	},
	{
		key: 'moving_seconds' as const,
		setting: 'duration',
		label: 'Fahrzeit',
		format: (v: number) => `${formatDecimal(v / 3600, 1)} h`
	},
	{
		key: 'tss' as const,
		setting: 'load',
		label: 'Belastung',
		format: (v: number) => `${Math.round(v)}`
	},
	{
		key: 'elevation_gain_meters' as const,
		setting: 'elevation',
		label: 'Höhenmeter',
		format: (v: number) => `${Math.round(v)} hm`
	}
];

export type ProgressMetricKey = (typeof progressMetrics)[number]['key'];

/** The weekly chart's field for a stored preference; an unknown one falls back to speed. */
export function metricKeyFor(setting: string | null): ProgressMetricKey {
	return progressMetrics.find((m) => m.setting === setting)?.key ?? 'avg_speed_kmh';
}
