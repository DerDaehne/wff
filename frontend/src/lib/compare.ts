import { apiFetch } from './api';

/** A rider's relative training-success change, never an absolute figure; null = not enough history yet. */
export interface CompareEntry {
	display_name: string;
	is_you: boolean;
	delta_ctl: number | null;
}

export interface CompareResponse {
	/** False exactly when the caller hasn't opted in: seeing requires being seen. */
	opted_in: boolean;
	entries: CompareEntry[];
}

export async function getCompare(): Promise<CompareResponse> {
	const res = await apiFetch('/api/compare');
	return res.json();
}
