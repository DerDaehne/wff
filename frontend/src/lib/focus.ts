import { tick } from 'svelte';

// ponytail: Rekta's "Removing entries" focus rule in WFF's own lines until Rekta exports this step.
const FOCUSABLE =
	'a[href], button:not(:disabled), input:not(:disabled), select:not(:disabled), textarea:not(:disabled), [tabindex]:not([tabindex="-1"])';

// Call before the removal starts (a busy button drops focus), and call the result once the row is gone.
export function keepFocus(row: Element): () => Promise<void> {
	const list = row.parentElement;
	if (!list || !row.contains(document.activeElement)) return async () => {};
	const index = [...list.children].indexOf(row);
	const before = [...document.querySelectorAll<HTMLElement>(FOCUSABLE)]
		.filter(
			(el) =>
				!list.contains(el) &&
				el.getClientRects().length > 0 &&
				el.compareDocumentPosition(list) & Node.DOCUMENT_POSITION_FOLLOWING
		)
		.at(-1);
	return async () => {
		await tick();
		const rows = list.isConnected ? [...list.children] : [];
		const to = rows[index] ?? rows[index - 1];
		(to?.querySelector<HTMLElement>(FOCUSABLE) ?? before)?.focus();
	};
}
