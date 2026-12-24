<script lang="ts">
	import { fromAction } from 'svelte/attachments';
	import { onMount } from 'svelte';
	import { resolve } from '$app/paths';
	import { getTrainingLoad, type DayLoad, type Insight } from '#lib/trainingload.ts';
	import {
		listActivities,
		formatDecimal,
		formatDistance,
		formatDuration,
		type ActivitySummary,
		type RideStory
	} from '#lib/rides.ts';
	import { ApiError } from '#lib/api.ts';
	import {
		getProgress,
		metricKeyFor,
		progressMetrics,
		type Progress,
		type ProgressMetricKey
	} from '#lib/progress.ts';
	import { getSettings } from '#lib/profile.ts';
	import { getPowerCurve, type PowerCurveHistoryPoint } from '#lib/powercurve.ts';
	import LineChart from '#lib/components/LineChart.svelte';
	import StoryCards, { statementLabel } from '#lib/components/StoryCards.svelte';
	import ZoneBars from '#lib/components/ZoneBars.svelte';
	import EmptyState from '#lib/components/EmptyState.svelte';
	import Loading from '#lib/components/Loading.svelte';
	import { panorama, pivot } from '#lib/rekta/rekta.js';

	// 'no-training-load': rides exist but none has a TSS (usually no FTP/LTHR yet), unlike 'no-activities'.
	let viewState: 'loading' | 'no-activities' | 'no-training-load' | 'error' | 'ready' =
		$state('loading');
	let series: DayLoad[] = $state([]);
	let insights: Insight[] = $state([]);
	let status = $state<RideStory | null>(null);
	let errorMessage = $state('');
	let progress = $state<Progress | null>(null);
	let activities: ActivitySummary[] = $state([]);

	// The pills share one chart frame, so no figure gets a panel of its own that is mostly a placeholder.
	type PillKey = ProgressMetricKey | 'endurance' | 'power';
	let activePill: PillKey = $state('avg_speed_kmh');
	// The profile's choice; in a trainer winter km and speed say nothing, so the weeks open on time instead.
	let preferredPill: PillKey = 'avg_speed_kmh';
	function openingPill(): PillKey {
		const outdoorFigure = preferredPill === 'avg_speed_kmh' || preferredPill === 'distance_meters';
		return progress?.mostly_indoor && outdoorFigure ? 'moving_seconds' : preferredPill;
	}
	let activeProgressMetric = $derived(progressMetrics.find((m) => m.key === activePill));

	let lastRide = $derived(activities[0] ?? null);

	function formatRideDay(a: ActivitySummary): string {
		return new Date(a.started_at).toLocaleDateString('de-DE', {
			weekday: 'short',
			day: '2-digit',
			month: '2-digit'
		});
	}

	// Per-ride figures, not a best-ever line; refetched per duration, as three are too few to be worth caching.
	const powerCurveDurations = [
		{ seconds: 300, label: '5 min' },
		{ seconds: 1200, label: '20 min' },
		{ seconds: 3600, label: '60 min' }
	];
	let powerCurveDuration = $state(1200);
	let powerCurveHistory: PowerCurveHistoryPoint[] = $state([]);
	// The rider's own FTP for the reference line; null means "not set", not zero.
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

	// The usual 95 %-of-best-20-minutes FTP rule, meaningful only at the 20-minute window.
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
			// Best effort: the weekly history is an extra panel, not a reason to fail the whole page.
			getProgress()
				.then((p) => {
					progress = p;
					activePill = openingPill();
				})
				.catch(() => {});
			// The chart opens on the rider's profile choice; failing to read it leaves the default.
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

	// TSB's place in −30…+25, the normal band of the backend's trainingstatus.go, clamped at the edges.
	let tsbShare = $derived(latestTSB === null ? 0 : Math.max(0, Math.min(1, (latestTSB + 30) / 55)));

	// gauge.label carries "Trainingsniveau: " itself; the band has its own label, so only the category remains.
	let gaugeCategory = $derived.by(() => status?.gauge?.label?.split(': ').pop() ?? '–');

	// The tag says the severity in a word too, so the square's colour is never the only signal.
	const severityWord: Record<Insight['severity'], string> = {
		success: 'passt',
		warning: 'achtung',
		info: 'tipp'
	};

	// In the order analyze/trainingstatus.go writes them: Fitness, Müdigkeit, Frische.
	let fitness = $derived(status?.stats[0]);
	let freshness = $derived(status?.stats[2]);

	// The first thing to do about it; on a short history there is no advice yet, only why.
	let advice = $derived(insights[0]?.action || insights[0]?.reason);

	let quietFacts = $derived(progress ? lifetimeFacts(progress) : []);
	function lifetimeFacts(p: Progress): string[] {
		const km = Math.round(p.lifetime_distance_meters / 1000).toLocaleString('de-DE');
		const weeks = p.current_streak_weeks;
		if (weeks < 1) return [`${km} km insgesamt`];
		return [`${km} km insgesamt`, `${weeks} ${weeks === 1 ? 'Woche' : 'Wochen'} am Stück gefahren`];
	}

	// Fitness over the weeks as the tile's sparkline, in Rekta's 200 × 28 sparkline box.
	let ctlSpark = $derived.by(() => {
		const v = series.map((d) => d.ctl);
		if (v.length < 2) return '';
		const lo = Math.min(...v);
		const span = Math.max(...v) - lo || 1;
		return v
			.map((y, i) => `${(i / (v.length - 1)) * 200},${26 - ((y - lo) / span) * 24}`)
			.join(' ');
	});

	// "Wirst du besser?" picks its figure from a facet pivot (Rekta: the facets of one thing).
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
	<Loading shape="tiles" />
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
	<!-- Rekta panorama: sections side by side on a wide screen, each scrolling alone; stacked on a phone. -->
	<div class="rk-panorama" aria-labelledby="home-title" {@attach fromAction(panorama)}>
		<section class="rk-sec overview" aria-labelledby="home-title">
			<!-- The state is the largest thing here, then what to do about it, then the tiles that say why. -->
			<header class="head">
				<p class="rk-kicker">Dein Trainingsstand</p>
				<h1 class="rk-hero" id="home-title">{status?.title || 'noch offen'}</h1>
				{#if advice}<p class="advice">{advice}</p>{/if}
			</header>

			<!-- Fitness and Frische tiles open "Ob du besser wirst" and "Wie es dir gerade geht": no number twice. -->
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
					{#if freshness}
						<!-- Frische as a position, not just a signed number: the one figure a hobbyist can't read cold. -->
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
								style="--rk-i: 0"
								onclick={() => open('form')}
							>
								{@render formBody()}
							</button>
						{:else}
							<div class="rk-tile rk-w2" style="--rk-i: 0">{@render formBody()}</div>
						{/if}
					{/if}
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
								class="rk-tile rk-w2 fitness"
								style="--rk-i: 1"
								onclick={() => open('trend')}
							>
								{@render trendBody()}
							</button>
						{:else}
							<div class="rk-tile rk-w2 fitness" style="--rk-i: 1">{@render trendBody()}</div>
						{/if}
					{/if}
					{#if lastRide}
						<a
							class="rk-tile rk-w2"
							style="--rk-i: 2"
							href={resolve('/(app)/rides/[id]', { id: String(lastRide.id) })}
						>
							<span class="rk-kicker">letzte Fahrt</span>
							<span class="ride-name" data-rk-carry>{lastRide.title}</span>
							<!-- A ride on a trainer went no km: its time instead. -->
							<span>
								{formatRideDay(lastRide)} · {lastRide.distance_meters != null
									? formatDistance(lastRide.distance_meters)
									: formatDuration(lastRide.moving_seconds)}
							</span>
						</a>
					{/if}
					{#if status?.gauge}
						<div class="rk-tile rk-w2" style="--rk-i: 3">
							<span class="rk-kicker">Trainingsniveau</span>
							<span class="rk-tile-msg level">{gaugeCategory}</span>
							<progress
								class="rk-progress"
								max="100"
								value={status.gauge.percent}
								aria-label="Trainingsniveau"
							></progress>
							{#if status.gauge.caption}<span>{status.gauge.caption}</span>{/if}
						</div>
					{/if}
				{/snippet}
			</StoryCards>
			<p class="rk-facts">
				{quietFacts.join(' · ')}{quietFacts.length > 0 ? ' · ' : ''}
				<a href={resolve('/(app)/rueckblick')}>dein Jahr {new Date().getFullYear()}</a>
			</p>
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

		<!-- Without a threshold pulse there is no distribution; the hint tile under the question says why. -->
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

		{#if progress}
			<section class="rk-sec">
				<h2 class="rk-group">Wirst du besser?</h2>
				<div
					class="rk-pivot facets"
					role="tablist"
					aria-label="Kennzahl wählen"
					{@attach fromAction(facetPivot)}
				>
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
							{const metric = $derived(progressMetrics.find((m) => m.key === p.key)!)}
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

	.advice {
		max-width: 48ch;
		margin-top: var(--rk-space-s);
	}

	.ride-name {
		font-size: var(--rk-font-size-sub);
		font-weight: var(--rk-font-weight-semibold);
	}

	/* Beside Frische where the overview is three tiles wide; on a phone a full row like the others. */
	@media (min-width: 760px) and (min-height: 481px) {
		.fitness {
			grid-column: span 1;
		}
	}

	.level {
		font-weight: var(--rk-font-weight-semibold);
	}

	/* Frische's position on a tile: the track in the tile's text colour, as Rekta draws progress on a tile. */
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

	/* No top margin: Rekta sets a section title's space-l to what follows. */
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
