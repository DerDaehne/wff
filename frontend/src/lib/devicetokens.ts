import { apiFetch } from './api';

/** Lets one device upload without a browser session; `token` is only in create()'s answer, never again. */
export interface DeviceToken {
	id: number;
	name: string;
	created_at: string;
	last_used_at: string | null;
	token?: string;
}

export async function listDeviceTokens(): Promise<DeviceToken[]> {
	const res = await apiFetch('/api/device-tokens');
	return res.json();
}

export async function createDeviceToken(name: string): Promise<DeviceToken> {
	const res = await apiFetch('/api/device-tokens', {
		method: 'POST',
		headers: { 'content-type': 'application/json' },
		body: JSON.stringify({ name })
	});
	return res.json();
}

export async function revokeDeviceToken(id: number): Promise<void> {
	await apiFetch(`/api/device-tokens/${id}`, { method: 'DELETE' });
}
