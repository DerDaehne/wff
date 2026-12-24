<script lang="ts">
	import { flushSync, type Snippet } from 'svelte';

	let {
		label,
		heading = false,
		onOpen,
		children
	}: { label: string; heading?: boolean; onOpen?: () => void; children: Snippet } = $props();

	const id = $props.id();

	// Built on the first opening. Rekta measures the part right after this event, so it has to stand by then.
	let built = $state(false);
	function beforeOpen(head: HTMLElement) {
		if (head.ariaExpanded === 'true') return;
		flushSync(() => (built = true));
		onOpen?.();
	}
</script>

{#snippet head()}
	<button
		class="rk-fold"
		type="button"
		aria-expanded="false"
		aria-controls={id}
		onclick={(e) => beforeOpen(e.currentTarget)}
		onkeydown={(e) => e.key === 'ArrowRight' && beforeOpen(e.currentTarget)}
	>
		<span class="rk-tree-row"><span class="rk-tree-twisty"></span><span>{label}</span></span>
	</button>
{/snippet}

<!-- Rekta's start() opens and closes it: a press, Enter, Space, → and ←. -->
{#if heading}
	<h2 class="rk-group">{@render head()}</h2>
{:else}
	{@render head()}
{/if}
<div class="rk-fold-body" {id} hidden>
	{#if built}{@render children()}{/if}
</div>
