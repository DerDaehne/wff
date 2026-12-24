<script lang="ts">
	import { onDestroy, onMount, tick } from 'svelte';
	import { resolve } from '$app/paths';
	import {
		listActivities,
		formatDistance,
		formatDuration,
		formatDecimal,
		type ActivitySummary
	} from '#lib/rides.ts';
	import { ApiError } from '#lib/api.ts';
	import { getSettings } from '#lib/profile.ts';
	import { zoneCharacter, zoneCode } from '#lib/zones.ts';
	import EmptyState from '#lib/components/EmptyState.svelte';
	import Loading from '#lib/components/Loading.svelte';
	import { compare } from '#lib/compare.svelte.ts';
	import { select } from '#lib/rekta/rekta.js';

	let viewState: 'loading' | 'empty' | 'error' | 'ready' = $state('loading');
	let rides: ActivitySummary[] = $state([]);
	let errorMessage = $state('');
	let primaryMetric = $state('distance');

	// A mode of its own, as outside it a tap opens the ride.
	let comparing = $state(false);
	let compareButton: HTMLButtonElement | undefined = $state();

	async function stopComparing() {
		comparing = false;
		compare.ids = [];
		await tick();
		compareButton?.focus();
	}

	onDestroy(() => {
		compare.ids = [];
	});

	// Rekta's selection starts with Ctrl+click; here every tap adds or removes, and a third ride replaces the first.
	function pickTwo(list: HTMLElement) {
		let picked: HTMLElement[] = [];
		const selection = select(list, {
			items: ':scope > li:not(.month)',
			appbar: document.querySelector<HTMLElement>('.rk-appbar'),
			onChange: (rows) => {
				const emptied = picked.length > 0 && rows.length === 0;
				picked = [
					...picked.filter((row) => rows.includes(row)),
					...rows.filter((row) => !picked.includes(row))
				];
				compare.ids = picked.map((row) => Number(row.dataset.ride));
				if (emptied) stopComparing();
			}
		});
		// Rekta's range and select-all keys would pick more than two.
		const picksMany = (e: KeyboardEvent) =>
			(e.shiftKey && /^(Arrow|Home|End)/.test(e.key)) ||
			((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'a');
		const refuseMany = (e: KeyboardEvent) => {
			if (!picksMany(e)) return;
			e.preventDefault();
			e.stopPropagation();
		};
		const pick = (e: Event) => {
			const row = (e.target as Element).closest<HTMLElement>('[data-ride]');
			if (!row || (e instanceof KeyboardEvent && e.key !== ' ' && e.key !== 'Enter')) return;
			e.preventDefault();
			e.stopPropagation();
			const oldest = picked.length === 2 && !picked.includes(row) ? picked[0] : null;
			selection.toggle(row);
			if (oldest) selection.toggle(oldest);
			row.focus({ preventScroll: true });
		};
		list.addEventListener('keydown', refuseMany, true);
		list.addEventListener('click', pick, true);
		list.addEventListener('keydown', pick, true);
		return selection.destroy;
	}

	type Figure = { metric: string; value: string; label: string };

	function loadFigure(ride: ActivitySummary): Figure[] {
		if (ride.training_stress_score === null) return [];
		return [{ metric: 'load', value: ride.training_stress_score.toFixed(0), label: 'Belastung' }];
	}

	// A trainer ride has no km and no speed: time, pulse and load, in the order of its own tiles.
	function indoorFigures(ride: ActivitySummary): Figure[] {
		const figures = [
			{ metric: 'duration', value: formatDuration(ride.moving_seconds), label: 'Dauer' }
		];
		if (ride.avg_heart_rate !== null) {
			figures.push({
				metric: 'heart_rate',
				value: `${ride.avg_heart_rate.toFixed(0)} bpm`,
				label: '⌀ Puls'
			});
		}
		return [...figures, ...loadFigure(ride)];
	}

	function outdoorFigures(ride: ActivitySummary): Figure[] {
		const figures = [
			{ metric: 'distance', value: formatDistance(ride.distance_meters), label: 'Distanz' },
			{ metric: 'duration', value: formatDuration(ride.moving_seconds), label: 'Dauer' }
		];
		if (ride.moving_seconds > 0 && ride.distance_meters !== null) {
			figures.push({
				metric: 'speed',
				value: `${formatDecimal((ride.distance_meters / ride.moving_seconds) * 3.6, 1)} km/h`,
				label: '⌀ Tempo'
			});
		}
		return [...figures, ...loadFigure(ride)];
	}

	// The ride hero's order, so list and detail agree; missing figures drop out, so no preference leaves a gap.
	function figuresFor(ride: ActivitySummary): Figure[] {
		if (ride.indoor) return indoorFigures(ride);
		const figures = outdoorFigures(ride);
		const preferred = figures.filter((f) => f.metric === primaryMetric);
		const rest = figures.filter((f) => f.metric !== primaryMetric);
		return [...preferred, ...rest].slice(0, 3);
	}

	onMount(async () => {
		try {
			rides = await listActivities();
			viewState = rides.length === 0 ? 'empty' : 'ready';
			// Best effort: without the preference the default order stands.
			getSettings()
				.then((settings) => (primaryMetric = settings.primary_metric ?? 'distance'))
				.catch(() => {});
		} catch (err) {
			errorMessage =
				err instanceof ApiError ? err.message : 'Fahrten konnten nicht geladen werden.';
			viewState = 'error';
		}
	});

	function rideDate(iso: string): string {
		return new Date(iso).toLocaleDateString('de-DE', {
			weekday: 'short',
			day: '2-digit',
			month: '2-digit',
			year: 'numeric'
		});
	}

	// By month, as an anchor in a long history; rides arrive newest-first, so one linear scan groups them.
	let monthGroups = $derived.by(() => {
		const out: { key: string; label: string; rides: ActivitySummary[] }[] = [];
		for (const ride of rides) {
			const d = new Date(ride.started_at);
			const key = `${d.getFullYear()}-${d.getMonth()}`;
			const open = out.at(-1);
			if (open?.key === key) open.rides.push(ride);
			else out.push({ key, label: monthLabel(d), rides: [ride] });
		}
		return out;
	});

	function monthLabel(d: Date): string {
		const label = d.toLocaleDateString('de-DE', { month: 'long', year: 'numeric' });
		return label.charAt(0).toUpperCase() + label.slice(1);
	}
</script>

{#snippet face(ride: ActivitySummary)}
	<span class="when">
		<b data-rk-carry>{ride.title}</b>
		<span class="rk-meta">{rideDate(ride.started_at)}</span>
		{#if ride.indoor}<span class="rk-tag">drinnen</span>{/if}
		{#if ride.is_shared}<span class="rk-tag">geteilt</span>{/if}
	</span>
	<!-- The character in words; the zone strip only shows it, so screen readers skip it. -->
	{#if ride.zones && ride.zones.zones.some((z) => z.share > 0)}
		<span class="rk-meta">
			{zoneCharacter(ride.zones)}{ride.zones.assumed ? ' (geschätzt)' : ''}
		</span>
		<span class="rk-shares zones" aria-hidden="true">
			{#each ride.zones.zones.filter((z) => z.share > 0) as z (z.key)}
				<span data-rk-code={zoneCode[z.key]} style="--rk-v: {z.share}"></span>
			{/each}
		</span>
	{/if}
	<span class="figures">
		{#each figuresFor(ride) as figure (figure.metric)}
			<span class="figure">
				<b>{figure.value}</b>
				<span class="rk-meta">{figure.label}</span>
			</span>
		{/each}
	</span>
{/snippet}

{#if viewState === 'ready'}
	<p class="rk-actions tools">
		<button
			class="rk-btn"
			type="button"
			bind:this={compareButton}
			onclick={() => (comparing ? stopComparing() : (comparing = true))}
		>
			{comparing ? 'fertig' : 'vergleichen'}
		</button>
		{#if comparing}<span class="rk-hint" role="status">Tipp zwei Fahrten an.</span>{/if}
	</p>
{/if}

{#if viewState === 'loading'}
	<Loading shape="rows" />
{:else if viewState === 'error'}
	<p role="alert">{errorMessage}</p>
{:else if viewState === 'empty'}
	<EmptyState
		message="Noch keine Fahrten hochgeladen."
		actionHref={resolve('/(app)/upload')}
		actionLabel="Erste Fahrt hochladen"
	/>
{:else}
	{#key comparing}
		<ul class="rk-rows" aria-label="Fahrten" {@attach comparing && pickTwo}>
			{#each monthGroups as group (group.key)}
				<li class="month" aria-hidden={comparing || undefined}>
					<h2 class="rk-kicker">{group.label}</h2>
				</li>
				{#each group.rides as ride (ride.id)}
					{#if comparing}
						<li data-ride={ride.id}><div class="ride">{@render face(ride)}</div></li>
					{:else}
						<!-- The row is the link; it tilts back where pressed. -->
						<li>
							<a
								class="ride"
								href={resolve('/(app)/rides/[id]', { id: String(ride.id) })}
								data-rk-press
							>
								{@render face(ride)}
							</a>
						</li>
					{/if}
				{/each}
			{/each}
		</ul>
	{/key}
	<p class="rk-facts glossary-hint">
		Was „Belastung" genau bedeutet, steht im <a href={resolve('/(app)/glossar')}>Glossar</a>.
	</p>
{/if}

<style>
	.tools {
		margin-bottom: var(--rk-space-m);
	}

	.rk-rows > li.month {
		min-height: 0;
		padding: var(--rk-space-l) 0 0;
	}

	.rk-rows > li.month:first-child {
		padding-top: 0;
	}

	.rk-rows > li {
		flex-wrap: nowrap;
		align-items: center;
	}

	/* The whole row is the link: name, character and figures stacked, the same for every ride. */
	.ride {
		display: grid;
		gap: 2px;
		flex: 1;
		min-width: 0;
		padding-block: var(--rk-space-xs);
		color: inherit;
		text-decoration: none;
	}

	.when {
		display: flex;
		flex-wrap: wrap;
		align-items: baseline;
		gap: 0 var(--rk-space-s);
	}

	.zones {
		margin-block: var(--rk-space-xs) 2px;
	}

	.figures {
		display: flex;
		flex-wrap: wrap;
		gap: 0 var(--rk-space-l);
		margin-top: var(--rk-space-xs);
	}

	.figure {
		display: grid;
	}

	.figure b {
		font-size: var(--rk-font-size-sub);
		font-weight: var(--rk-font-weight-medium);
		font-variant-numeric: tabular-nums;
	}

	.glossary-hint {
		margin-top: var(--rk-space-xl);
	}
</style>
