<script lang="ts">
	import { fromAction } from 'svelte/attachments';
	import { page } from '$app/state';
	import { resolve } from '$app/paths';
	import { getYearReview, type YearReview } from '#lib/yearreview.ts';
	import { formatDistance, formatDuration } from '#lib/rides.ts';
	import { ApiError } from '#lib/api.ts';
	import EmptyState from '#lib/components/EmptyState.svelte';
	import { grid } from '#lib/rekta/rekta.js';
	import Loading from '#lib/components/Loading.svelte';

	let viewState: 'loading' | 'error' | 'ready' = $state('loading');
	let errorMessage = $state('');
	let review: YearReview | null = $state(null);

	let year = $derived(Number(page.url.searchParams.get('year')) || new Date().getFullYear());

	// Re-fetches when the year in the URL changes: prev/next navigate within this route, without a reload.
	$effect(() => {
		const requested = year;
		viewState = 'loading';
		getYearReview(requested)
			.then((r) => {
				review = r;
				viewState = 'ready';
			})
			.catch((err) => {
				errorMessage =
					err instanceof ApiError ? err.message : 'Rückblick konnte nicht geladen werden.';
				viewState = 'error';
			});
	});

	function rideDate(iso: string): string {
		return new Date(iso).toLocaleDateString('de-DE', {
			day: '2-digit',
			month: '2-digit',
			year: 'numeric'
		});
	}
</script>

{#snippet figure(value: string)}
	{const [number, unit] = $derived(value.split(' '))}
	<b>
		{number}{#if unit}<small>{unit}</small>{/if}
	</b>
{/snippet}

<header class="head">
	<h1 class="rk-title">Dein Jahr {year}</h1>
	<p class="rk-actions">
		<a class="rk-btn" href="{resolve('/(app)/rueckblick')}?year={year - 1}">← {year - 1}</a>
		<a class="rk-btn" href="{resolve('/(app)/rueckblick')}?year={year + 1}">{year + 1} →</a>
	</p>
</header>

{#if viewState === 'loading'}
	<Loading shape="tiles" />
{:else if viewState === 'error'}
	<p role="alert">{errorMessage}</p>
{:else if review && review.ride_count === 0}
	<EmptyState message="Keine Fahrten im Jahr {year}." />
{:else if review}
	<!-- The records open their ride and wear Rekta's success fill with the word, as a record on a ride does. -->
	<section class="rk-tiles" aria-label="Dein Jahr in Zahlen" {@attach fromAction(grid)}>
		<div class="rk-tile" style="--rk-i: 0">
			<span class="rk-stat">
				<b>{review.ride_count}</b><span>{review.ride_count === 1 ? 'Fahrt' : 'Fahrten'}</span>
			</span>
		</div>
		<!-- A year on the trainer went no km and no metre up: no tiles of 0. -->
		{#if review.distance_meters > 0}
			<div class="rk-tile rk-w2" style="--rk-i: 1">
				<span class="rk-stat">
					{@render figure(formatDistance(review.distance_meters))}<span>Distanz</span>
				</span>
			</div>
		{/if}
		{#if review.elevation_gain_meters > 0}
			<div class="rk-tile rk-w2" style="--rk-i: 2">
				<span class="rk-stat">
					<b>{Math.round(review.elevation_gain_meters)}<small>hm</small></b><span>Höhenmeter</span>
				</span>
			</div>
		{/if}
		<div class="rk-tile rk-w2" style="--rk-i: 3">
			<span class="rk-stat">
				{@render figure(formatDuration(review.moving_seconds))}<span>
					auf dem Rad{#if review.indoor_moving_seconds > 0}, davon {formatDuration(
							review.indoor_moving_seconds
						)} drinnen{/if}
				</span>
			</span>
		</div>
		{#if review.longest_ride}
			<a
				class="rk-tile rk-w2"
				data-status="success"
				style="--rk-i: 4"
				href={resolve('/(app)/rides/[id]', { id: String(review.longest_ride.activity_id) })}
			>
				<span class="rk-tile-word">Rekord</span>
				<span class="rk-kicker">deine weiteste Fahrt</span>
				<span class="rk-stat">
					{@render figure(formatDistance(review.longest_ride.value))}<span>
						am {rideDate(review.longest_ride.started_at)}
					</span>
				</span>
			</a>
		{/if}
		{#if review.hardest_ride}
			<a
				class="rk-tile rk-w2"
				data-status="success"
				style="--rk-i: 5"
				href={resolve('/(app)/rides/[id]', { id: String(review.hardest_ride.activity_id) })}
			>
				<span class="rk-tile-word">Rekord</span>
				<span class="rk-kicker">deine härteste Fahrt</span>
				<span class="rk-stat">
					<b>{Math.round(review.hardest_ride.value)}</b><span>
						Belastung, am {rideDate(review.hardest_ride.started_at)}
					</span>
				</span>
			</a>
		{/if}
	</section>
{/if}

<style>
	.head {
		display: grid;
		gap: var(--rk-space-s);
		margin-bottom: var(--rk-space-l);
	}
</style>
