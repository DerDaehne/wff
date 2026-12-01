import { apiFetch } from './api';

/** A single-use 72 h registration link any signed-in rider can mint; `token` is returned only here, once. */
export interface CreatedInvite {
	token: string;
	expires_at: string;
}

export async function createInvite(username: string, displayName: string): Promise<CreatedInvite> {
	const res = await apiFetch('/api/invites', {
		method: 'POST',
		headers: { 'content-type': 'application/json' },
		body: JSON.stringify({ username, display_name: displayName })
	});
	return res.json();
}
