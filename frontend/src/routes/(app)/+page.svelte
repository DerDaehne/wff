<script lang="ts">
	import { onMount } from 'svelte';
	import { resolve } from '$app/paths';
	import { getTrainingLoad, type DayLoad, type Insight } from '$lib/trainingload';
	import {
		listActivities,
		formatDecimal,
		formatDuration,
		type ActivitySummary,
		type RideStory
	} from '$lib/rides';
	import { ApiError } from '$lib/api';
	import {
		getProgress,
		metricKeyFor,
		progressMetrics,
		type Progress,
		type ProgressMetricKey
	} from '$lib/progress';
	import { getSettings } from '$lib/profile';
	import { getPowerCurve, type PowerCurveHistoryPoint } from '$lib/powercurve';
	import LineChart from '$lib/components/LineChart.svelte';
	import StoryCards, { statementLabel } from '$lib/components/StoryCards.svelte';
	import ZoneBars from '$lib/components/ZoneBars.svelte';
	import EmptyState from '$lib/components/EmptyState.svelte';
	import { panorama, pivot } from '$lib/rekta/rekta.js';

	// 'no-activities' (upload something) and 'no-training-load' (activities
	// exist, but none has a computed TSS — almost always missing FTP/LTHR in
	// the profile, not actually "nothing uploaded") are deliberately distinct:
	// they need different, accurate messages.
	let viewState: 'loading' | 'no-activities' | 'no-training-load' | 'error' | 'ready' =
		$state('loading');
	let series: DayLoad[] = $state([]);
	let insights: Insight[] = $state([]);
	let status = $state<RideStory | null>(null);
	let errorMessage = $state('');
	let progress = $state<Progress | null>(null);
	let activities: ActivitySummary[] = $state([]);

	// The merged "Wirst du besser?" section (Nocturne v3, direction B): one
	// pill row picks which of six figures the chart below shows — the four
	// weekly Week fields, plus the two figures ("Puls-Effizienz", "Leistung")
	// that used to be their own separate panels with their own empty charts.
	// Folding them together means every pill always has a chart frame to
	// land in, instead of three sections where two are usually a heading, a
	// paragraph and a placeholder.
	type PillKey = ProgressMetricKey | 'endurance' | 'power';
	let activePill: PillKey = $state('avg_speed_kmh');
	// The figure the rider chose in the profile (#616). In a trainer winter
	// (#1958) km and speed say nothing about the training, so the weeks open on
	// their time instead, unless time or load was the choice anyway.
	let preferredPill: PillKey = 'avg_speed_kmh';
	function openingPill(): PillKey {
		const outdoorFigure = preferredPill === 'avg_speed_kmh' || preferredPill === 'distance_meters';
		return progress?.mostly_indoor && outdoorFigure ? 'moving_seconds' : preferredPill;
	}
	let activeProgressMetric = $derived(progressMetrics.find((m) => m.key === activePill));

	// The four "auf einen Blick" figures around the pictogram (#657). Lifetime
	// km and the streak load with `progress`, slightly after the rest of the
	// page — the "–" placeholder covers that gap instead of a layout jump.
	let lastRide = $derived(activities[0] ?? null);

	function formatRideDay(a: ActivitySummary): string {
		return new Date(a.started_at).toLocaleDateString('de-DE', {
			weekday: 'short',
			day: '2-digit',
			month: '2-digit'
		});
	}

	// Power-curve trend (#593): "is my power at this duration going up",
	// answered by the ride-by-ride figures themselves rather than a
	// monotonic best-ever line. Fetched per duration, not all three at once —
	// three durations is little enough that refetching on a click is simpler
	// than caching all of them client-side.
	const powerCurveDurations = [
		{ seconds: 300, label: '5 min' },
		{ seconds: 1200, label: '20 min' },
		{ seconds: 3600, label: '60 min' }
	];
	let powerCurveDuration = $state(1200);
	let powerCurveHistory: PowerCurveHistoryPoint[] = $state([]);
	// The rider's own configured FTP (#562), for the reference line below —
	// null just means "not set", not "zero".
	let configuredFtpWatts: number | null = $state(null);

	$effect(() => {
		const duration = powerCurveDuration;
		getPowerCurve(duration)
			.then((h) => (powerCurveHistory = h))
			.catch(() => {});
	});

	let powerCurveTimestamps = $derived(
		powerCurveHistory.map((p) => new Date(p.started_at).getTime())
	);

	// FTP estimate (#594): the usual 95%-of-best-20-minutes rule, applied to
	// the same per-ride figures the trend chart already shows — only
	// meaningful at the 20-minute window, never at 5 or 60.
	let estimatedFtpSeries = $derived(powerCurveHistory.map((p) => p.watts * 0.95));

	let powerCurveSeries = $derived.by(() => {
		const series: { name: string; values: number[]; description?: string }[] = [
			{
				name: 'Leistung',
				values: powerCurveHistory.map((p) => p.watts)
			}
		];
		if (powerCurveDuration !== 1200) return series;
		series.push({
			name: 'Geschätzte FTP (95 %)',
			values: estimatedFtpSeries,
			description:
				'Übliche Faustregel: 95 % der besten 20-Minuten-Leistung einer Fahrt gilt als Schätzung für die Schwellenleistung (FTP).'
		});
		return series;
	});

	onMount(async () => {
		try {
			const [trainingLoad, fetchedActivities] = await Promise.all([
				getTrainingLoad(),
				listActivities()
			]);
			activities = fetchedActivities;
			series = trainingLoad.series;
			insights = trainingLoad.insights;
			status = trainingLoad.status;
			// Best effort: the weekly history is an extra panel, not a reason to
			// fail the whole page.
			getProgress()
				.then((p) => {
					progress = p;
					activePill = openingPill();
				})
				.catch(() => {});
			// The chart opens on the figure the rider chose in their profile
			// (#616); failing to read it just means the default stands.
			getSettings()
				.then((settings) => {
					preferredPill = metricKeyFor(settings.primary_metric);
					activePill = openingPill();
					configuredFtpWatts = settings.ftp_watts;
				})
				.catch(() => {});
			if (series.length > 0) {
				viewState = 'ready';
			} else if (activities.length > 0) {
				viewState = 'no-training-load';
			} else {
				viewState = 'no-activities';
			}
		} catch (err) {
			errorMessage =
				err instanceof ApiError ? err.message : 'Trainingsdaten konnten nicht geladen werden.';
			viewState = 'error';
		}
	});

	let dayTimestamps = $derived(series.map((d) => new Date(d.date).getTime()));

	function formatDay(ts: number): string {
		return new Date(ts).toLocaleDateString('de-DE', { day: '2-digit', month: '2-digit' });
	}

	let latestTSB = $derived(series.length > 0 ? series[series.length - 1].tsb : null);

	// Frische (TSB) as a position on the zone ramp (Nocturne v3, direction B
	// §1.4/D4) — the raw signed number means nothing to a hobbyist without
	// training background, same reasoning the ride-detail IF Skala-Band was
	// built for. −30…+25 is the range the app's own training-status backend
	// treats as the normal band (trainingstatus.go), clamped at the edges
	// rather than cut off.
	let tsbShare = $derived(latestTSB === null ? 0 : Math.max(0, Math.min(1, (latestTSB + 30) / 55)));

	// gauge.label bakes in "Trainingsniveau: " itself (#611) — fine for the
	// old tile, which had no label of its own, but redundant now that this
	// sits in a Fact Band with its own external "Trainingsniveau" label
	// (Nocturne v3): stripped down to just the category name so the value
	// isn't "Trainingsniveau: Einstieg" wrapping under its own heading twice.
	let gaugeCategory = $derived.by(() => status?.gauge?.label?.split(': ').pop() ?? '–');

	// An insight's severity is one of Rekta's statuses already; the tag says it
	// in a word too, so the square's colour is never the only signal.
	const severityWord: Record<Insight['severity'], string> = {
		success: 'passt',
		warning: 'achtung',
		info: 'tipp'
	};

	// status.stats come in the order analyze/trainingstatus.go writes them:
	// Fitness, Müdigkeit, Frische.
	let fitness = $derived(status?.stats[0]);
	let fatigue = $derived(status?.stats[1]);
	let freshness = $derived(status?.stats[2]);

	// Fitness over the weeks as the tile's sparkline (Rekta: a live tile carries
	// its recent trend), in the 200 × 28 box Rekta draws sparklines in.
	let ctlSpark = $derived.by(() => {
		const v = series.map((d) => d.ctl);
		if (v.length < 2) return '';
		const lo = Math.min(...v);
		const span = Math.max(...v) - lo || 1;
		return v
			.map((y, i) => `${(i / (v.length - 1)) * 200},${26 - ((y - lo) / span) * 24}`)
			.join(' ');
	});

	// "Wirst du besser?" picks its figure from a facet pivot (Rekta: the facets
	// of one thing).
	let pills = $derived([
		...progressMetrics.map((m) => ({ key: m.key as PillKey, label: m.label })),
		...(progress && progress.endurance.statements.length > 0
			? [{ key: 'endurance' as PillKey, label: 'Puls-Effizienz' }]
			: []),
		{ key: 'power' as PillKey, label: 'Leistung' }
	]);

	function facetPivot(el: HTMLElement) {
		const strip = pivot(el, { onSelect: (i) => (activePill = pills[i].key) });
		return { destroy: strip.destroy };
	}
</script>

{#if viewState === 'loading'}
	<p>Lädt…</p>
{:else if viewState === 'error'}
	<p role="alert">{errorMessage}</p>
{:else if viewState === 'no-activities'}
	<EmptyState
		heading="Willkommen"
		message="Noch keine Aktivitäten hochgeladen."
		actionHref={resolve('/(app)/upload')}
		actionLabel="Erste Fahrt hochladen"
	/>
{:else if viewState === 'no-training-load'}
	<EmptyState
		heading="Fast fertig"
		message="Fahrten sind hochgeladen, aber es fehlt eine FTP- oder Puls-Schwellenwert-Konfiguration, um daraus eine Trainingsbelastung zu berechnen."
		actionHref={resolve('/(app)/profile')}
		actionLabel="FTP/LTHR im Profil hinterlegen"
	/>
{:else if viewState === 'ready'}
	<!-- A Rekta panorama (layout.md, #1115): the place's named sections side
	     by side on a wide screen, each scrolling on its own, stacked on a
	     phone; rekta.js panorama() gives it the wheel and the keys. -->
	<div class="rk-panorama" aria-labelledby="home-title" use:panorama>
		<section class="rk-sec overview" aria-labelledby="home-title">
			<!-- The answer first (#602): what the training says is the one title of
	     this place; the tiles below are the figures behind it. -->
			<header class="head">
				<p class="rk-kicker">Dein Trainingsstand</p>
				<h1 class="rk-title" id="home-title">{status?.title || 'Dein Trainingsstand'}</h1>
			</header>

			<!-- One Rekta tile grid (#657 "auf einen Blick"), tiles sized by what they
	     hold. Fitness and Frische are also the answers to "Ob du besser wirst"
	     and "Wie es dir gerade geht": one tile each, opening that answer's
	     sheet, instead of the same number twice. -->
			<StoryCards
				statements={status?.statements ?? []}
				label="Auf einen Blick"
				own={['trend', 'form']}
				context={{
					form: {
						xValues: dayTimestamps,
						series: [{ name: 'Frische', values: series.map((d) => d.tsb) }],
						xFormat: formatDay,
						yFormat: (y) => (Math.abs(y) < 0.05 ? '0' : formatDecimal(y, 1)),
						caption: 'Verlauf der letzten Wochen'
					},
					trend: {
						xValues: dayTimestamps,
						series: [{ name: 'Fitness', values: series.map((d) => d.ctl) }],
						xFormat: formatDay,
						yFormat: (y) => formatDecimal(y, 1),
						caption: 'Verlauf der letzten Wochen'
					}
				}}
			>
				{#snippet tiles({ open, has })}
					{#if fitness}
						{#snippet trendBody()}
							<span class="rk-kicker">{statementLabel.trend}</span>
							<span class="rk-stat"><b>{fitness.value}</b><span>{fitness.label}</span></span>
							{#if ctlSpark}
								<svg class="rk-spark" viewBox="0 0 200 28" aria-hidden="true">
									<polyline pathLength="1" points={ctlSpark} />
								</svg>
							{/if}
						{/snippet}
						{#if has('trend')}
							<button
								type="button"
								class="rk-tile rk-w2"
								style="--rk-i: 0"
								onclick={() => open('trend')}
							>
								{@render trendBody()}
							</button>
						{:else}
							<div class="rk-tile rk-w2" style="--rk-i: 0">{@render trendBody()}</div>
						{/if}
					{/if}
					{#if fatigue}
						<div class="rk-tile" style="--rk-i: 1">
							<span class="rk-stat"><b>{fatigue.value}</b><span>{fatigue.label}</span></span>
						</div>
					{/if}
					<div class="rk-tile" style="--rk-i: 2">
						<span class="rk-stat">
							<b
								>{progress ? Math.round(progress.lifetime_distance_meters / 1000) : '–'}<small
									>km</small
								></b
							>
							<span>insgesamt gefahren</span>
						</span>
					</div>
					{#if freshness}
						<!-- Frische as a position, not just a signed number (D4): the one figure
				     a hobbyist can't read cold. -->
						{#snippet formBody()}
							<span class="rk-kicker">{statementLabel.form}</span>
							<span class="rk-stat"><b>{freshness.value}</b><span>{freshness.label}</span></span>
							<span class="fact-scale" style="--fact-share: {tsbShare}">
								<span class="fact-scale-marker"></span>
							</span>
							<span class="fact-scale-ends"><span>ausgelaugt</span><span>frisch</span></span>
						{/snippet}
						{#if has('form')}
							<button
								type="button"
								class="rk-tile rk-w2"
								style="--rk-i: 3"
								onclick={() => open('form')}
							>
								{@render formBody()}
							</button>
						{:else}
							<div class="rk-tile rk-w2" style="--rk-i: 3">{@render formBody()}</div>
						{/if}
					{/if}
					{#if status?.gauge}
						<div class="rk-tile rk-w2" style="--rk-i: 4">
							<span class="rk-stat"><b>{gaugeCategory}</b><span>Trainingsniveau</span></span>
							<progress
								class="rk-progress"
								max="100"
								value={status.gauge.percent}
								aria-label="Trainingsniveau"
							></progress>
							{#if status.gauge.caption}<span class="rk-tile-msg">{status.gauge.caption}</span>{/if}
						</div>
					{/if}
					<div class="rk-tile" style="--rk-i: 5">
						<span class="rk-stat">
							<b>{progress ? progress.current_streak_weeks : '–'}<small>Wochen</small></b>
							<span>am Stück gefahren</span>
						</span>
					</div>
					{#if lastRide}
						<a
							class="rk-tile rk-w2"
							style="--rk-i: 6"
							href={resolve('/(app)/rides/[id]', { id: String(lastRide.id) })}
						>
							<span class="rk-kicker">letzte Fahrt</span>
							<span class="rk-stat">
								{#if lastRide.distance_meters != null}
									<b>{formatDecimal(lastRide.distance_meters / 1000, 1)}<small>km</small></b>
								{:else}
									<!-- A ride on a trainer (#1957) went no km: its time instead. -->
									{@const [value, unit] = formatDuration(lastRide.moving_seconds).split(' ')}
									<b>{value}<small>{unit}</small></b>
								{/if}
								<span>{formatRideDay(lastRide)}</span>
							</span>
						</a>
					{/if}
					<a class="rk-tile" style="--rk-i: 7" href={resolve('/(app)/rueckblick')}>
						<span class="rk-kicker">dein Jahr</span>
						<span class="rk-stat"
							><b>{new Date().getFullYear()}</b><span>Jahresrückblick</span></span
						>
					</a>
				{/snippet}
			</StoryCards>
		</section>

		<section class="rk-sec">
			<h2 class="rk-group">Wie sich das entwickelt hat</h2>
			<p class="sub">
				Fitness wächst langsam über Wochen, Müdigkeit steigt und fällt mit den letzten Tagen. Wo die
				Frische-Linie über null liegt, bist du erholt.
			</p>
			<LineChart
				xValues={dayTimestamps}
				series={[
					{
						name: 'Fitness',
						values: series.map((d) => d.ctl),
						description:
							'Fachbegriff CTL: dein Trainingsumfang der letzten 6 Wochen. Steigt langsam, fällt langsam — das ist deine Grundlage.'
					},
					{
						name: 'Müdigkeit',
						values: series.map((d) => d.atl),
						description:
							'Fachbegriff ATL: die Belastung der letzten Woche. Reagiert schnell auf einzelne harte Fahrten.'
					},
					{
						name: 'Frische',
						values: series.map((d) => d.tsb),
						description:
							'Fachbegriff TSB: Fitness minus Müdigkeit. Über null bist du erholt, unter null steckst du in einer Belastungsphase.'
					}
				]}
				xFormat={formatDay}
				yFormat={(y) => (Math.abs(y) < 0.05 ? '0' : formatDecimal(y, 1))}
				ariaLabel="Verlauf von Fitness, Müdigkeit und Frische"
				height={260}
				baseline={0}
			/>
			<p class="rk-facts">
				Fitness, Müdigkeit, Frische — was dahinter steckt, steht im
				<a href={resolve('/(app)/glossar')}>Glossar</a>.
			</p>
		</section>

		{#if insights.length > 0}
			<section class="rk-sec">
				<h2 class="rk-group">Was du jetzt tun kannst</h2>
				<p class="sub">
					Aus deinem Trainingsverlauf abgeleitet — mit Begründung, damit du es nachvollziehen
					kannst.
				</p>
				<ul class="rk-rows insights">
					{#each insights as insight, i (i)}
						<li>
							<div>
								{#if insight.action}<p class="insight-action">{insight.action}</p>{/if}
								<p class="rk-facts">{insight.reason}</p>
							</div>
							<span class="rk-tag" data-status={insight.severity}>
								{severityWord[insight.severity]}
							</span>
						</li>
					{/each}
				</ul>
			</section>
		{/if}

		<!-- The distribution and what it says. Without a threshold pulse there is
	     no distribution, and the hint tile under the question says why. -->
		{#if progress && (progress.zones.total_seconds > 0 || progress.zones.statements.length > 0)}
			<section class="rk-sec">
				<h2 class="rk-group">Wie hart fährst du eigentlich?</h2>
				{#if progress.zones.total_seconds > 0}
					<p class="sub">
						Die letzten vier Wochen, aufgeteilt nach Puls. Die Verteilung entscheidet mehr über den
						Fortschritt als jede einzelne Fahrt — und der häufigste Fehler ist, ständig im mittleren
						Bereich zu fahren.
					</p>
					<ZoneBars
						distribution={progress.zones}
						label="Zeit in den Pulsbereichen der letzten Wochen"
					/>
				{/if}
				<StoryCards statements={progress.zones.statements} label="Deine Verteilung" />
			</section>
		{/if}

		<!-- One frame for every "am I getting better" figure (Nocturne v3): the
	     facet pivot picks which one the chart shows. -->
		{#if progress}
			<section class="rk-sec">
				<h2 class="rk-group">Wirst du besser?</h2>
				<!-- Rekta's facet pivot (rekta.js pivot()): the strip glides by the
			     facet's place in the order, its panel slides in, ← → Home End move. -->
				<div class="rk-pivot facets" role="tablist" aria-label="Kennzahl wählen" use:facetPivot>
					{#each pills as p (p.key)}
						<button
							type="button"
							role="tab"
							id="facet-{p.key}"
							aria-controls="facet-panel-{p.key}"
							aria-selected={activePill === p.key}
							tabindex={activePill === p.key ? 0 : -1}
						>
							{p.label}
						</button>
					{/each}
				</div>

				{#each pills as p (p.key)}
					<div
						role="tabpanel"
						id="facet-panel-{p.key}"
						aria-labelledby="facet-{p.key}"
						hidden={activePill !== p.key}
					>
						{#if p.key === 'endurance'}
							{#if progress.endurance.weeks.length >= 2}
								<LineChart
									xValues={progress.endurance.weeks.map((w) => new Date(w.start).getTime())}
									series={[
										{
											name: progress.endurance.from_power ? 'Leistung je Puls' : 'Tempo je Puls',
											values: progress.endurance.weeks.map((w) => w.value)
										}
									]}
									xFormat={formatDay}
									yFormat={(v: number) =>
										progress?.endurance.from_power ? String(Math.round(v)) : formatDecimal(v, 1)}
									ariaLabel="Wochenverlauf {progress.endurance.unit}"
									height={220}
								/>
							{:else}
								<p class="rk-empty">Noch nicht genug vergleichbare Fahrten für diesen Verlauf.</p>
							{/if}
							<p class="rk-facts caption">
								{progress.endurance.from_power
									? 'Steigt die Linie, leistet dein Herz für dieselben Watt weniger Arbeit.'
									: 'Steigt die Linie, leistet dein Herz für dasselbe Tempo weniger Arbeit.'}
								({progress.endurance.unit})
							</p>
						{:else if p.key === 'power'}
							<fieldset class="rk-segments durations">
								<legend class="rk-sr">Dauer wählen</legend>
								{#each powerCurveDurations as d (d.seconds)}
									<label>
										<input
											type="radio"
											name="power-duration"
											value={d.seconds}
											bind:group={powerCurveDuration}
										/>
										{d.label}
									</label>
								{/each}
							</fieldset>
							{#if powerCurveHistory.length > 0}
								<LineChart
									xValues={powerCurveTimestamps}
									series={powerCurveSeries}
									xFormat={formatDay}
									yFormat={(y) => `${Math.round(y)} W`}
									ariaLabel="Verlauf der besten Leistung"
									height={220}
								/>
							{:else}
								<p class="rk-empty">
									Noch keine Fahrt mit Leistungsdaten, die lang genug für diese Dauer war.
								</p>
							{/if}
							<p class="rk-facts caption">
								Deine beste Leistung für diese Dauer, Fahrt für Fahrt.
								{#if powerCurveDuration === 1200 && configuredFtpWatts !== null}
									· Deine hinterlegte FTP: {configuredFtpWatts} W
								{/if}
							</p>
						{:else}
							{@const metric = progressMetrics.find((m) => m.key === p.key)!}
							<LineChart
								xValues={progress.weeks.map((w) => new Date(w.start).getTime())}
								series={[{ name: metric.label, values: progress.weeks.map((w) => w[metric.key]) }]}
								xFormat={formatDay}
								yFormat={metric.format}
								ariaLabel="Wochenverlauf {metric.label}"
								height={220}
							/>
							<p class="rk-facts caption">
								Woche für Woche statt Fahrt für Fahrt — einzelne Ausfahrten sagen zu wenig.
							</p>
						{/if}
					</div>
				{/each}

				{#if activeProgressMetric}
					<StoryCards statements={progress.statements} label="Fortschritt über die Wochen" />
				{:else if activePill === 'endurance'}
					<StoryCards statements={progress.endurance.statements} label="Ausdauer über die Wochen" />
				{/if}
			</section>
		{/if}
		<span class="rk-panorama-end" aria-hidden="true"></span>
	</div>
{/if}

<style>
	.head {
		margin-bottom: var(--rk-space-l);
	}

	.head .rk-title {
		margin-top: var(--rk-space-xs);
	}

	/* Frische's position on a tile: the track in the tile's own text colour,
	   as Rekta draws progress on a tile. */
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

	/* Under a section title Rekta sets the space above (layout.md, "A
	   section's space": the title stands space-l from what follows). */
	.sub {
		max-width: 60ch;
		margin-bottom: var(--rk-space-m);
		color: var(--rk-text-contrast-high);
	}

	.insights > li {
		flex-wrap: nowrap;
		align-items: flex-start;
	}

	.insight-action {
		font-weight: var(--rk-font-weight-semibold);
	}

	.facets,
	.durations {
		margin-bottom: var(--rk-space-m);
	}

	.caption {
		margin-top: var(--rk-space-s);
	}
</style>
