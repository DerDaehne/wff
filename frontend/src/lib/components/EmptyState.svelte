<script lang="ts">
	// heading is optional: a page with its own <h1> above the {#if} needs no second one.
	let {
		heading,
		message,
		actionHref,
		actionLabel
	}: {
		heading?: string;
		message: string;
		actionHref?: string;
		actionLabel?: string;
	} = $props();
</script>

<div>
	{#if heading}
		<h1 class="rk-title">{heading}</h1>
	{/if}
	<div class="rk-empty">
		<p>{message}</p>
		{#if actionHref && actionLabel}
			<!-- eslint-disable-next-line svelte/no-navigation-without-resolve -- callers pass an already resolved path -->
			<p><a href={actionHref}>{actionLabel}</a></p>
		{/if}
	</div>
</div>

<style>
	h1 {
		margin-bottom: var(--rk-space-m);
	}

	/* Prose keeps the measure used elsewhere in the app, never edge to edge. */
	.rk-empty {
		max-width: 60ch;
	}
</style>
