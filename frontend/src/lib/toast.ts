// The (app) layout hands its Rekta toaster over here; without an undo button Rekta adds no words of its own.
import type { Toaster } from '$lib/rekta/rekta.js';

let current: Toaster | null = null;

export function setToaster(toaster: Toaster | null) {
	current = toaster;
}

export function toast(text: string) {
	current?.show(text);
}
