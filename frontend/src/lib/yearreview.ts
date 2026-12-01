import { apiFetch } from './api';

/** A year's standout ride and its number: TSS for the hardest ride, metres for the longest. */
export interface RideHighlight {
	activity_id: number;
	started_at: string;
	value: number;
}

export interface YearReview {
	year: number;
	ride_count: number;
	distance_meters: number;
	elevation_gain_meters: number;
	moving_seconds: number;
	/** The part of moving_seconds on a trainer. */
	indoor_moving_seconds: number;
	hardest_ride?: RideHighlight | null;
	longest_ride?: RideHighlight | null;
}

export async function getYearReview(year: number): Promise<YearReview> {
	const res = await apiFetch(`/api/me/year-review?year=${year}`);
	return res.json();
}
