import { tick } from 'svelte';

const FOCUSABLE =
	'a[href], button:not(:disabled), input:not(:disabled), select:not(:disabled), textarea:not(:disabled), [tabindex]:not([tabindex="-1"])';

// Rekta collections.md, "Removing entries": when the row that has focus goes,
// focus moves to the next row, or the one before at the end; with no row left
// (or none that takes focus), to the tab stop before the list. Call it before
// the removal starts (a busy button drops focus), call what it returns once
// the row is gone from the state.
// ponytail: WFF's own lines until Rekta exports this step (kabai #1950).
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
