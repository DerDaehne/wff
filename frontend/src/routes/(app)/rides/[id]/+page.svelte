<script lang="ts">
	import { fromAction } from 'svelte/attachments';
	import { tileSpan } from '#lib/tilefit.ts';
	import { carried } from '#lib/carried.svelte.ts';
	import { zoneCharacter, zoneCode } from '#lib/zones.ts';
	import { onMount, onDestroy } from 'svelte';
	import { page } from '$app/state';
	import { resolve } from '$app/paths';
	import { goto } from '$app/navigation';
	import type { Map } from 'maplibre-gl';
	import {
		getActivitySamples,
		getActivityWeather,
		getActivityStory,
		getActivityLaps,
		deleteActivity,
		getActivityBike,
		updateActivityBike,
		formatDistance,
		formatDuration,
		formatDecimal,
		type Sample,
		type WeatherSummary,
		type RideStory,
		type RideStat,
		type Lap
	} from '#lib/rides.ts';
	import { getShareStatus, createShare, revokeShare, type ShareStatus } from '#lib/share.ts';
	import { listBikes, type Bike } from '#lib/bikes.ts';
	import { ApiError } from '#lib/api.ts';
	import LineChart from '#lib/components/LineChart.svelte';
	import StoryCards, { statementLabel } from '#lib/components/StoryCards.svelte';
	import Loading from '#lib/components/Loading.svelte';
	import ZoneBars from '#lib/components/ZoneBars.svelte';
	import { confirm, pivot } from '#lib/rekta/rekta.js';
	import { toast } from '#lib/toast.ts';

	let viewState: 'loading' | 'error' | 'ready' = $state('loading');
	let errorMessage = $state('');
	let samples: Sample[] = $state([]);
	let weather: WeatherSummary | null = $state(null);
	let story: RideStory | null = $state(null);
	let storyFailed = $state(false);
	const openedAs = carried.title;
	let title = $derived.by(() => story?.title || openedAs || (storyFailed ? 'Deine Fahrt' : ''));
	// Only some devices record laps; an empty list means no splits, so the panel just doesn't render.
	let laps: Lap[] = $state([]);
	let mapContainer: HTMLDivElement = $state()!;
	let map: Map | null = null;
	let mapRequested = false;
	let mapFailed = $state(false);
	let destroyed = false;

	// Karte and Analyse stay mounted, only hidden: the map is expensive to tear down and recreate.
	let activeTab: 'uebersicht' | 'karte' | 'analyse' = $state('uebersicht');
	const allTabs = [
		{ key: 'uebersicht', label: 'Übersicht' },
		{ key: 'karte', label: 'Karte' },
		{ key: 'analyse', label: 'Analyse' }
	] as const;
	function facetPivot(el: HTMLElement) {
		const strip = pivot(el, { onSelect: (i) => (activeTab = tabs[i].key) });
		return { destroy: strip.destroy };
	}

	// Best effort: a ride renders fine without knowing whether it's shared.
	let shareStatus: ShareStatus | null = $state(null);
	let shareBusy = $state(false);
	let shareUrl = $derived.by(() => {
		const token = shareStatus?.token;
		return token ? `${page.url.origin}/share/${token}` : '';
	});

	async function share() {
		shareBusy = true;
		try {
			shareStatus = await createShare(Number(page.params.id));
		} finally {
			shareBusy = false;
		}
	}

	async function unshare() {
		shareBusy = true;
		try {
			shareStatus = await revokeShare(Number(page.params.id));
		} finally {
			shareBusy = false;
		}
	}

	let deleteBusy = $state(false);
	let deleteError = $state('');

	// All bikes are offered, retired ones too: fixing a mistake may credit a bike the rider no longer owns.
	let bikeList: Bike[] = $state([]);
	let currentBikeId: number | null = $state(null);
	let bikeBusy = $state(false);
	let bikeError = $state('');

	async function changeBike(e: Event) {
		const value = (e.currentTarget as HTMLSelectElement).value;
		const bikeId = value === '' ? null : Number(value);
		bikeBusy = true;
		bikeError = '';
		try {
			await updateActivityBike(Number(page.params.id), bikeId);
			currentBikeId = bikeId;
		} catch (err) {
			bikeError = err instanceof ApiError ? err.message : 'Rad konnte nicht geändert werden.';
		} finally {
			bikeBusy = false;
		}
	}

	async function deleteRide() {
		const label = story?.subtitle ? `Fahrt vom ${story.subtitle}` : 'diese Fahrt';
		// Rekta's question sheet; keeping the ride is the safe, focused answer.
		const ok = await confirm({
			kicker: 'löschen',
			title: `${label} löschen?`,
			text: 'Das kann nicht rückgängig gemacht werden.',
			ok: 'löschen',
			cancel: 'behalten',
			safe: 'cancel'
		});
		if (!ok) return;
		deleteBusy = true;
		deleteError = '';
		try {
			await deleteActivity(Number(page.params.id));
			await goto(resolve('/(app)/rides'));
		} catch (err) {
			deleteError = err instanceof ApiError ? err.message : 'Fahrt konnte nicht gelöscht werden.';
			deleteBusy = false;
		}
	}

	async function copyShareLink() {
		await navigator.clipboard.writeText(shareUrl);
		toast('Link kopiert');
	}

	// MapLibre paint takes a resolved colour, not var(--x), so the token is read here and follows the scheme.
	function cssColor(variable: string, fallback: string): string {
		return getComputedStyle(document.documentElement).getPropertyValue(variable).trim() || fallback;
	}

	function trackColor(): string {
		return cssColor('--rk-accent', '#010205');
	}

	// OpenFreeMap's dark style ("fiord", same tiles, no key), so the map follows the colour scheme like the page.
	function mapStyleUrl(): string {
		// A theme chosen in the app (Rekta prefs, data-theme) wins over the system.
		const chosen = document.documentElement.dataset.theme;
		const dark = chosen
			? chosen === 'dark'
			: window.matchMedia?.('(prefers-color-scheme: dark)').matches;
		return `https://tiles.openfreemap.org/styles/${dark ? 'fiord' : 'liberty'}`;
	}

	function hasAnyValue(values: (number | null)[]): boolean {
		return values.some((v) => v !== null);
	}

	// Elapsed minutes since the first sample: a real time axis, not an array index.
	let elapsedMinutes = $derived.by(() => {
		if (samples.length === 0) return [];
		const start = new Date(samples[0].time).getTime();
		return samples.map((s) => (new Date(s.time).getTime() - start) / 60000);
	});

	function formatSpeed(mps: number | null): string {
		if (mps === null) return '–';
		return `${formatDecimal(mps * 3.6, 1)} km/h`;
	}

	// formatDuration shows whole minutes; a lap can be well under one, and "0 min" reads as broken.
	function formatLapTime(seconds: number): string {
		return seconds < 60 ? `${seconds} s` : formatDuration(seconds);
	}

	function formatElapsed(minutes: number): string {
		if (minutes >= 60) {
			const h = Math.floor(minutes / 60);
			const m = Math.round(minutes % 60);
			return `${h}:${String(m).padStart(2, '0')} h`;
		}
		return `${Math.round(minutes)} min`;
	}

	let hasElevation = $derived(hasAnyValue(samples.map((s) => s.altitude_meters)));

	let ifStat: RideStat | null = $derived.by(
		() => story?.detail_stats?.find((s) => s.label.startsWith('Intensität')) ?? null
	);
	// Each figure once: what a tile with a question already shows is left out of the plain ones.
	let plainStats: RideStat[] = $derived.by(() => {
		const told = (story?.statements ?? []).flatMap((s) =>
			(s.metrics ?? []).map((m) => ({ ...m, record: s.kind === 'milestone' }))
		);
		return (story?.detail_stats ?? []).filter(
			(stat) =>
				!told.some(
					(m) =>
						m.value === stat.value &&
						m.unit === stat.unit &&
						(m.record || plainLabel(m.label) === plainLabel(stat.label))
				)
		);
	});

	/** "Belastung (TSS)" and "Belastung (geschätzt)" are the same figure. */
	function plainLabel(label: string): string {
		return label.replace(/ \(.*\)$/, '');
	}

	// IF is on a real 0–~1.2 scale (1.0 = at threshold): a genuine position to mark, not a made-up percentage.
	let ifShare = $derived(
		ifStat ? Math.max(0, Math.min(1, parseFloat(ifStat.value.replace(',', '.')))) : 0
	);
	let hasPower = $derived(hasAnyValue(samples.map((s) => s.power_watts)));
	let hasHeartRate = $derived(hasAnyValue(samples.map((s) => s.heart_rate)));
	// Prefer power (more directly trainable) when both are present.
	let showPower = $derived(hasPower);
	let showHeartRate = $derived(!hasPower && hasHeartRate);

	// One filter for coordinate and sample, so the colour-coded track's values never drift from their points.
	let trackSamples = $derived(
		samples.filter(
			(s): s is Sample & { lat: number; lon: number } => s.lat !== null && s.lon !== null
		)
	);
	let gpsCoords = $derived(trackSamples.map((s) => [s.lon, s.lat] as [number, number]));
	// No position (a trainer ride), no map: no Karte facet; samples load before render, so it never flickers.
	let hasMap = $derived(gpsCoords.length > 1);
	let tabs = $derived(hasMap ? allTabs : allTabs.filter((t) => t.key !== 'karte'));

	// The metric colouring the track, from what the samples recorded (power before heart rate, as in Analyse).
	type ColorMetric = 'none' | 'speed' | 'power' | 'heart_rate';
	let colorMetric: ColorMetric = $state('none');
	let mapReady = $state(false);

	let colorMetrics = $derived([
		{ key: 'none' as ColorMetric, label: 'Einfarbig' },
		...(hasPower ? [{ key: 'power' as ColorMetric, label: 'Leistung' }] : []),
		...(hasHeartRate ? [{ key: 'heart_rate' as ColorMetric, label: 'Puls' }] : []),
		{ key: 'speed' as ColorMetric, label: 'Tempo' }
	]);

	const colorMetricLabels: Record<Exclude<ColorMetric, 'none'>, string> = {
		speed: 'Tempo',
		power: 'Leistung',
		heart_rate: 'Puls'
	};

	function haversineMeters(a: [number, number], b: [number, number]): number {
		const R = 6371000;
		const toRad = (d: number) => (d * Math.PI) / 180;
		const dLat = toRad(b[1] - a[1]);
		const dLon = toRad(b[0] - a[0]);
		const h =
			Math.sin(dLat / 2) ** 2 +
			Math.cos(toRad(a[1])) * Math.cos(toRad(b[1])) * Math.sin(dLon / 2) ** 2;
		return 2 * R * Math.asin(Math.sqrt(h));
	}

	// Speed from GPS distance and time (samples carry none); over 120 km/h is a GPS glitch, not a descent.
	function segmentValue(
		metric: ColorMetric,
		a: (typeof trackSamples)[number],
		b: (typeof trackSamples)[number]
	): number | null {
		if (metric === 'speed') {
			const seconds = (new Date(b.time).getTime() - new Date(a.time).getTime()) / 1000;
			if (seconds <= 0) return null;
			const kmh = (haversineMeters([a.lon, a.lat], [b.lon, b.lat]) / seconds) * 3.6;
			return kmh <= 120 ? kmh : null;
		}
		if (metric === 'power') {
			if (a.power_watts === null || b.power_watts === null) return null;
			return (a.power_watts + b.power_watts) / 2;
		}
		if (metric === 'heart_rate') {
			if (a.heart_rate === null || b.heart_rate === null) return null;
			return (a.heart_rate + b.heart_rate) / 2;
		}
		return null;
	}

	function percentile(sorted: number[], p: number): number {
		const i = Math.min(sorted.length - 1, Math.max(0, Math.round((sorted.length - 1) * p)));
		return sorted[i];
	}

	type StretchFeature = {
		type: 'Feature';
		properties: { value: number };
		geometry: { type: 'LineString'; coordinates: [number, number][] };
	};

	// ~15 s stretches: power and pulse flicker per second, and per-second widths drew as hatching.
	const STRETCH_MS = 15_000;
	function stretchesByValue(metric: ColorMetric, track: typeof trackSamples): StretchFeature[] {
		const features: StretchFeature[] = [];
		let coordinates: [number, number][] = [];
		let sum = 0;
		let count = 0;
		let start = 0;
		const close = () => {
			if (count > 0) {
				const value = sum / count;
				features.push({
					type: 'Feature',
					properties: { value },
					geometry: { type: 'LineString', coordinates }
				});
			}
			coordinates = [];
			sum = 0;
			count = 0;
		};
		for (let i = 0; i < track.length - 1; i++) {
			const a = track[i];
			const b = track[i + 1];
			const value = segmentValue(metric, a, b);
			// A gap (sensor dropout) gets no feature, so the plain track shows through.
			if (value === null) {
				close();
				continue;
			}
			if (count === 0) {
				coordinates = [[a.lon, a.lat]];
				start = new Date(a.time).getTime();
			}
			coordinates.push([b.lon, b.lat]);
			sum += value;
			count++;
			if (new Date(b.time).getTime() - start >= STRETCH_MS) close();
		}
		close();
		return features;
	}

	// 5th/95th percentile, not min/max: one GPS outlier or missed heartbeat would wash out the whole ramp.
	function valueRange(values: number[]): { lo: number; hi: number } {
		const sorted = [...values].sort((x, y) => x - y);
		const lo = percentile(sorted, 0.05);
		const hi = Math.max(percentile(sorted, 0.95), lo + 1);
		return { lo, hi };
	}

	let coloredTrack = $derived.by(() => {
		if (colorMetric === 'none' || trackSamples.length < 2) return null;
		const features = stretchesByValue(colorMetric, trackSamples);
		if (features.length === 0) return null;
		return { features, ...valueRange(features.map((f) => f.properties.value)) };
	});

	function legendFormat(metric: ColorMetric, value: number): string {
		if (metric === 'speed') return `${value.toFixed(0)} km/h`;
		if (metric === 'power') return `${Math.round(value)} W`;
		if (metric === 'heart_rate') return `${Math.round(value)} bpm`;
		return '';
	}

	// Temperature only: an average headwind cancels out on an out-and-back; wind is the story's job, per heading.
	let conditions = $derived.by(() => {
		if (!weather || weather.buckets_enriched === 0) return [];
		if (weather.avg_temperature_celsius == null) return [];
		return [`${Math.round(weather.avg_temperature_celsius)} °C`];
	});

	onMount(async () => {
		try {
			const activityId = Number(page.params.id);
			samples = await getActivitySamples(activityId);
			colorMetric = hasAnyValue(samples.map((s) => s.power_watts))
				? 'power'
				: hasAnyValue(samples.map((s) => s.heart_rate))
					? 'heart_rate'
					: 'speed';
			viewState = 'ready';
			// Best effort: a ride not yet enriched still shows its map and curves rather than an error.
			getActivityStory(activityId)
				.then((s) => (story = s))
				.catch(() => (storyFailed = true));
			getActivityWeather(activityId)
				.then((w) => (weather = w))
				.catch(() => {});
			getShareStatus(activityId)
				.then((s) => (shareStatus = s))
				.catch(() => {});
			getActivityLaps(activityId)
				.then((l) => (laps = l))
				.catch(() => {});
			listBikes()
				.then((b) => (bikeList = b))
				.catch(() => {});
			getActivityBike(activityId)
				.then((id) => (currentBikeId = id))
				.catch(() => {});
		} catch (err) {
			errorMessage = err instanceof ApiError ? err.message : 'Fahrt konnte nicht geladen werden.';
			viewState = 'error';
		}
	});

	// Created on the first look at Karte: visible by then, as a map made behind a hidden tab stays blank.
	$effect(() => {
		if (mapRequested || activeTab !== 'karte' || !mapContainer) return;
		mapRequested = true;
		showMap().catch(() => {
			mapRequested = false;
			mapFailed = true;
		});
	});

	async function showMap() {
		const { createRideMap } = await import('#lib/ridemap.ts');
		if (destroyed) return;
		mapFailed = false;
		map = createRideMap(mapContainer, mapStyleUrl(), gpsCoords);
		map.on('load', () => {
			map?.addSource('track', {
				type: 'geojson',
				data: {
					type: 'Feature',
					properties: {},
					geometry: { type: 'LineString', coordinates: gpsCoords }
				}
			});
			map?.addLayer({
				id: 'track',
				type: 'line',
				source: 'track',
				paint: { 'line-color': trackColor(), 'line-width': 3 }
			});
			mapReady = true;
		});
	}

	// Over the plain track, so a gap shows the line, not a hole; rebuilt per change, as lo and hi are baked in.
	$effect(() => {
		// mapReady first: `map` isn't reactive, and an effect that returns before reading state never reruns.
		if (!mapReady || !map) return;
		if (map.getLayer('track-colored')) {
			map.removeLayer('track-colored');
			map.removeSource('track-colored');
		}
		const colored = coloredTrack;
		if (!colored) return;
		const { features, lo, hi } = colored;
		map.addSource('track-colored', {
			type: 'geojson',
			// geojson-vt's default simplification dropped whole stretches of these metre-short segments.
			tolerance: 0,
			data: { type: 'FeatureCollection', features }
		});
		map.addLayer({
			id: 'track-colored',
			type: 'line',
			source: 'track-colored',
			// The value as line width in ink, as Rekta has no colour ramp for data; round joins so stretches flow on.
			layout: { 'line-cap': 'round', 'line-join': 'round' },
			paint: {
				'line-color': trackColor(),
				'line-width': ['interpolate', ['linear'], ['get', 'value'], lo, 3, hi, 12]
			}
		});
	});

	onDestroy(() => {
		destroyed = true;
		map?.remove();
	});
</script>

{#if viewState !== 'error'}
	<header class="head">
		<p class="rk-kicker">
			{#if story}
				{story.subtitle}{conditions[0] ? ` · ${conditions[0]}` : ''}
			{:else if !storyFailed}
				<span class="rk-ghost"></span>
			{/if}
		</p>
		<h1 class="rk-title">
			{#if title}{title}{:else}<span class="rk-sr">Fahrt</span><span class="rk-ghost"></span>{/if}
		</h1>
	</header>
{/if}

{#if viewState === 'loading'}
	<Loading shape="tiles" />
{:else if viewState === 'error'}
	<p role="alert">{errorMessage}</p>
{:else}
	<div
		class="rk-pivot facets"
		role="tablist"
		aria-label="Ansicht wählen"
		{@attach fromAction(facetPivot)}
	>
		{#each tabs as t (t.key)}
			<button
				type="button"
				role="tab"
				id="ride-tab-{t.key}"
				aria-controls="ride-panel-{t.key}"
				aria-selected={activeTab === t.key}
				tabindex={activeTab === t.key ? 0 : -1}
			>
				{t.label}
			</button>
		{/each}
	</div>

	<div
		role="tabpanel"
		id="ride-panel-uebersicht"
		aria-labelledby="ride-tab-uebersicht"
		hidden={activeTab !== 'uebersicht'}
	>
		<!-- The ride's shape first: a hobbyist reads an elevation profile faster than any number on the page. -->
		{#if hasElevation}
			<div class="elevation-strip">
				<LineChart
					xValues={elapsedMinutes}
					series={[{ name: 'Höhe', values: samples.map((s) => s.altitude_meters) }]}
					xFormat={formatElapsed}
					yFormat={(y) => `${Math.round(y)} m`}
					ariaLabel="Höhenprofil"
					height={64}
					bare
				/>
			</div>
		{/if}

		{#if !story && !storyFailed}<Loading shape="tiles" />{/if}
		<StoryCards
			statements={story?.statements ?? []}
			label="Einordnung dieser Fahrt"
			own={['effort', 'zones']}
			context={{
				...(showPower || showHeartRate
					? {
							effort: {
								xValues: elapsedMinutes,
								series: [
									showPower
										? { name: 'Leistung', values: samples.map((s) => s.power_watts) }
										: { name: 'Herzfrequenz', values: samples.map((s) => s.heart_rate) }
								],
								xFormat: formatElapsed,
								yFormat: (y: number) => `${Math.round(y)}${showPower ? ' W' : ' bpm'}`,
								caption: 'Verlauf während der Fahrt'
							}
						}
					: {}),
				...(hasElevation
					? {
							climb: {
								xValues: elapsedMinutes,
								series: [{ name: 'Höhe', values: samples.map((s) => s.altitude_meters) }],
								xFormat: formatElapsed,
								yFormat: (y: number) => `${Math.round(y)} m`,
								caption: 'Höhenprofil dieser Fahrt'
							}
						}
					: {})
			}}
		>
			{#snippet tiles({ open, has })}
				{#if ifStat && has('effort')}
					<!-- Intensity as a position, not a bare 1,09 (same idea as Frische). -->
					<button
						type="button"
						class="rk-tile rk-w2"
						style="--rk-i: 0"
						onclick={() => open('effort')}
					>
						<span class="rk-kicker">{statementLabel.effort}</span>
						<span class="rk-stat"><b>{ifStat.value}</b><span>{ifStat.label}</span></span>
						<span class="fact-scale" style="--fact-share: {ifShare}">
							<span class="fact-scale-marker"></span>
						</span>
						<span class="fact-scale-ends"><span>ruhig</span><span>Vollgas</span></span>
					</button>
				{/if}
				{#if story?.zones && has('zones')}
					<button
						type="button"
						class="rk-tile rk-w2"
						style="--rk-i: 1"
						onclick={() => open('zones')}
					>
						<span class="rk-kicker">{statementLabel.zones}</span>
						<span class="rk-tile-msg">{zoneCharacter(story.zones)}</span>
						<span class="rk-shares" aria-hidden="true">
							{#each story.zones.zones.filter((z) => z.share > 0) as z (z.key)}
								<span data-rk-code={zoneCode[z.key]} style="--rk-v: {z.share}"></span>
							{/each}
						</span>
					</button>
				{/if}
			{/snippet}
		</StoryCards>

		{#if plainStats.length > 0}
			<h2 class="rk-group figures-title">Zahlen</h2>
			<section class="rk-tiles" aria-label="Zahlen">
				{#each plainStats as stat (stat.label)}
					<div class={['rk-tile', tileSpan([stat]) !== 'one' && 'rk-w2']} style="--rk-i: 3">
						<span class="rk-stat">
							<b>
								{stat.value}{#if stat.unit}<small>{stat.unit}</small>{/if}
							</b>
							<span>{stat.label}</span>
						</span>
					</div>
				{/each}
			</section>
		{/if}

		<section class="sec">
			<h2 class="rk-group">Teilen und verwalten</h2>
			{#if shareStatus?.active}
				<div class="rk-field">
					<label class="rk-label" for="share-url">
						Geteilt per Link — Kennzahlen ohne Login sichtbar
					</label>
					<input
						id="share-url"
						class="rk-input"
						type="text"
						readonly
						value={shareUrl}
						onclick={(e) => e.currentTarget.select()}
					/>
				</div>
				<p class="rk-actions">
					<button class="rk-btn rk-btn--primary" type="button" onclick={copyShareLink}>
						Link kopieren
					</button>
					<button class="rk-btn" type="button" onclick={unshare} disabled={shareBusy}>
						teilen beenden
					</button>
				</p>
			{:else}
				<p class="rk-actions">
					<button class="rk-btn" type="button" onclick={share} disabled={shareBusy}>
						per Link teilen
					</button>
					<!-- eslint-disable-next-line svelte/no-navigation-without-resolve -- server download endpoint, not an app route -->
					<a class="rk-btn" href="/api/activities/{page.params.id}/export">Original-Datei laden</a>
				</p>
			{/if}

			{#if bikeList.length > 0}
				<div class="rk-field bike" data-status={bikeError ? 'error' : undefined}>
					<label class="rk-label" for="ride-bike">Rad</label>
					<select
						id="ride-bike"
						class="rk-input"
						value={currentBikeId ?? ''}
						disabled={bikeBusy}
						onchange={changeBike}
					>
						<option value="">Kein Rad</option>
						{#each bikeList as bike (bike.id)}
							<option value={bike.id}>{bike.name}{bike.retired_at ? ' (stillgelegt)' : ''}</option>
						{/each}
					</select>
					{#if bikeError}<p class="rk-hint" role="alert">{bikeError}</p>{/if}
				</div>
			{/if}

			<p class="rk-actions delete">
				<button
					class="rk-btn"
					data-status="error"
					type="button"
					onclick={deleteRide}
					disabled={deleteBusy}
				>
					löschen
				</button>
			</p>
			{#if deleteError}
				<p class="rk-empty" data-status="error" role="alert">{deleteError}</p>
			{/if}
		</section>
	</div>

	{#if hasMap}
		<div
			role="tabpanel"
			id="ride-panel-karte"
			aria-labelledby="ride-tab-karte"
			hidden={activeTab !== 'karte'}
		>
			<section class="sec first">
				<h2 class="rk-group">Wo du gefahren bist</h2>
				<fieldset class="rk-segments">
					<legend class="rk-sr">Strecke zeigen nach</legend>
					{#each colorMetrics as m (m.key)}
						<label>
							<input type="radio" name="track-metric" value={m.key} bind:group={colorMetric} />
							{m.label}
						</label>
					{/each}
				</fieldset>
				{#if mapFailed}
					<p class="rk-empty" data-status="error" role="alert">
						Die Karte konnte nicht geladen werden. Wechsle kurz die Ansicht, um es erneut zu
						versuchen.
					</p>
				{/if}
				<div class="map" bind:this={mapContainer}></div>
				{#if coloredTrack}
					<div class="color-legend">
						<span class="color-legend-bar"></span>
						<span class="rk-meta color-legend-labels">
							<span>{legendFormat(colorMetric, coloredTrack.lo)}</span>
							<span>{colorMetricLabels[colorMetric as Exclude<ColorMetric, 'none'>]}</span>
							<span>{legendFormat(colorMetric, coloredTrack.hi)}</span>
						</span>
					</div>
				{/if}
			</section>

			<section class="sec">
				<h2 class="rk-group">Bergauf, bergab</h2>
				<p class="sub">Höhe über dem Meer im Verlauf der Fahrt</p>
				{#if hasElevation}
					<LineChart
						xValues={elapsedMinutes}
						series={[{ name: 'Höhe', values: samples.map((s) => s.altitude_meters) }]}
						xFormat={formatElapsed}
						yFormat={(y) => `${Math.round(y)} m`}
						ariaLabel="Höhenprofil"
						height={160}
					/>
				{:else}
					<p class="rk-empty">Für diese Fahrt wurden keine Höhendaten aufgezeichnet.</p>
				{/if}
			</section>
		</div>
	{/if}

	<div
		role="tabpanel"
		id="ride-panel-analyse"
		aria-labelledby="ride-tab-analyse"
		hidden={activeTab !== 'analyse'}
	>
		{#if story?.zones && story.zones.total_seconds > 0}
			<section class="sec first">
				<h2 class="rk-group">Wo dein Puls lag</h2>
				<p class="sub">
					Der Durchschnittspuls verrät nicht, ob du gleichmäßig unterwegs warst oder zwischendurch
					hart. Diese Aufteilung schon.
				</p>
				<ZoneBars distribution={story.zones} label="Zeit in den Pulsbereichen dieser Fahrt" />
			</section>
		{/if}

		<section class="sec">
			{#if showPower}
				<h2 class="rk-group">Wie viel Kraft du aufs Pedal gebracht hast</h2>
				<p class="sub">Leistung in Watt — höher heißt kräftiger getreten</p>
				<LineChart
					xValues={elapsedMinutes}
					series={[{ name: 'Leistung', values: samples.map((s) => s.power_watts) }]}
					xFormat={formatElapsed}
					yFormat={(y) => `${Math.round(y)} W`}
					ariaLabel="Leistung"
					height={160}
				/>
			{:else if showHeartRate}
				<h2 class="rk-group">Wie schnell dein Herz geschlagen hat</h2>
				<p class="sub">Herzfrequenz in Schlägen pro Minute — höher heißt anstrengender</p>
				<LineChart
					xValues={elapsedMinutes}
					series={[{ name: 'Herzfrequenz', values: samples.map((s) => s.heart_rate) }]}
					xFormat={formatElapsed}
					yFormat={(y) => `${Math.round(y)} bpm`}
					ariaLabel="Herzfrequenz"
					height={160}
				/>
			{:else}
				<h2 class="rk-group">Wie anstrengend es war</h2>
				<p class="rk-empty">
					Für diese Fahrt wurden weder Leistung noch Puls aufgezeichnet — dafür braucht das Rad
					einen Leistungsmesser oder einen Pulsgurt.
				</p>
			{/if}
		</section>

		{#if laps.length > 0}
			<section class="sec">
				<h2 class="rk-group">Zwischenzeiten</h2>
				<p class="sub">Runden, die dein Gerät selbst markiert hat</p>
				<!-- Rekta's table: on a narrow place its rows stack (container query). -->
				<div class="rk-table-wrap">
					<table class="rk-table">
						<thead>
							<tr>
								<th scope="col">Runde</th>
								<th scope="col">Zeit</th>
								<th scope="col">Distanz</th>
								<th scope="col">⌀ Leistung</th>
								<th scope="col">⌀ Puls</th>
								<th scope="col">⌀ Tempo</th>
							</tr>
						</thead>
						<tbody>
							{#each laps as lap (lap.lap_index)}
								<tr>
									<th scope="row">Runde {lap.lap_index + 1}</th>
									<td data-label="Zeit">{formatLapTime(lap.elapsed_seconds)}</td>
									<td data-label="Distanz">{formatDistance(lap.distance_meters)}</td>
									<td data-label="⌀ Leistung">
										{lap.avg_power_watts !== null ? `${Math.round(lap.avg_power_watts)} W` : '–'}
									</td>
									<td data-label="⌀ Puls">
										{lap.avg_heart_rate !== null ? `${Math.round(lap.avg_heart_rate)} bpm` : '–'}
									</td>
									<td data-label="⌀ Tempo">{formatSpeed(lap.avg_speed_mps)}</td>
								</tr>
							{/each}
						</tbody>
					</table>
				</div>
			</section>
		{/if}
	</div>
{/if}

<style>
	.head {
		margin-bottom: var(--rk-space-m);
	}

	.head .rk-title {
		margin-top: var(--rk-space-xs);
	}

	.facets {
		margin-bottom: var(--rk-space-m);
	}

	.elevation-strip {
		margin-bottom: var(--rk-space-m);
	}

	.figures-title {
		margin-bottom: var(--rk-space-m);
	}

	/* Intensity's position on a tile: the track in the tile's text colour, as Rekta draws progress on a tile. */
	.rk-tile .fact-scale {
		display: block;
		height: 4px;
		background: color-mix(in srgb, currentColor 20%, transparent);
	}

	.rk-tile .fact-scale-marker {
		box-shadow: 0 0 0 2px var(--rk-surface);
	}

	.rk-tile .fact-scale-ends {
		margin: 0;
	}

	.sec {
		margin-top: var(--rk-space-xl);
		display: grid;
		gap: var(--rk-space-m);
	}

	.sec.first {
		margin-top: 0;
	}

	.sec > :global(*) {
		max-width: 100%;
	}

	.sub {
		max-width: 60ch;
		margin-top: calc(-1 * var(--rk-space-s));
		color: var(--rk-text-contrast-high);
	}

	.rk-field {
		width: min(100%, 36rem);
	}

	.map {
		width: 100%;
		height: 320px;
	}

	.color-legend {
		width: 100%;
	}

	/* A wedge, thin to thick, the same as the line on the map. */
	.color-legend-bar {
		display: block;
		height: 10px;
		background: var(--rk-accent);
		clip-path: polygon(0 45%, 100% 0, 100% 100%, 0 55%);
	}

	.color-legend-labels {
		display: flex;
		justify-content: space-between;
		margin-top: var(--rk-space-xs);
	}

	.rk-table-wrap {
		width: 100%;
	}
</style>
