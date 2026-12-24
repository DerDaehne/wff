<script lang="ts">
	// Placeholders in the shape of what is coming, so nothing jumps when it arrives.
	let { shape }: { shape: 'tiles' | 'rows' } = $props();
</script>

<div class="rk-region" aria-busy="true">
	<p class="rk-sr" role="status">Lädt…</p>
	{#if shape === 'rows'}
		<ul class="rk-rows" aria-hidden="true">
			{#each { length: 6 }, i (i)}
				<li><span class="rk-ghost"></span></li>
			{/each}
		</ul>
	{:else}
		<div class="rk-tiles" aria-hidden="true">
			{#each { length: 4 }, i (i)}
				<span class="rk-ghost rk-w2 tile"></span>
			{/each}
		</div>
	{/if}
</div>

<style>
	.tile {
		width: auto;
		height: auto;
	}
</style>
