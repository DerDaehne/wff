import { apiFetch } from './api';
import type { RideStory } from './rides';

export interface DayLoad {
	date: string;
	tss: number;
	ctl: number;
	atl: number;
	tsb: number;
}

/** An empty action means the data does not support advice yet; only the reason is shown. */
export interface Insight {
	action: string;
	reason: string;
	severity: 'info' | 'success' | 'warning';
}

export interface TrainingLoad {
	series: DayLoad[];
	insights: Insight[];
	/** "How am I doing?" in a ride story's shape, so the dashboard and the ride detail present it alike. */
	status: RideStory;
}

export async function getTrainingLoad(): Promise<TrainingLoad> {
	const res = await apiFetch('/api/training-load');
	const data = await res.json();
	// Go encodes a nil slice as null, not []: no rides yet (or none with a TSS) hits this.
	return {
		series: data.series ?? [],
		insights: data.insights ?? [],
		status: {
			...data.status,
			stats: data.status?.stats ?? [],
			statements: data.status?.statements ?? []
		}
	};
}
