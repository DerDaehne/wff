<script lang="ts" module>
	import type { RideStatement } from '#lib/rides.ts';

	// The kicker says which question a statement answers, so nobody has to infer it from the sentence.
	export const statementLabel: Record<RideStatement['kind'], string> = {
		effort: 'Wie hart war es',
		load: 'Was es gebracht hat',
		pace: 'Wie schnell du warst',
		climb: 'Wie gut du geklettert bist',
		endurance: 'Ob es bis zum Schluss trug',
		context: 'Warum es sich so anfühlte',
		comparison: 'Im Vergleich zu sonst',
		form: 'Wie es dir gerade geht',
		trend: 'Ob du besser wirst',
		endurance_trend: 'Ob deine Ausdauer wächst',
		zones: 'Wie du die Zeit verteilt hast',
		calories: 'Was es an Energie gekostet hat',
		milestone: 'Persönlicher Rekord',
		estimate: 'Was noch geschätzt ist',
		hint_profile: 'Dafür fehlt noch etwas',
		hint_history: 'Dafür fehlt noch etwas'
	};
</script>

<script lang="ts">
	import { fromAction } from 'svelte/attachments';
	import { resolve } from '$app/paths';
	import type { Snippet } from 'svelte';
	import Sheet from './Sheet.svelte';
	import LineChart from './LineChart.svelte';
	import { grid } from '#lib/rekta/rekta.js';
	import { tileSpan } from '#lib/tilefit.ts';

	// A kind's sheet chart from history already on the page; keyed by kind, since a sheet shows one kind's items.
	interface SparkContext {
		xValues: number[];
		series: { name: string; values: (number | null)[] }[];
		xFormat: (x: number) => string;
		yFormat?: (y: number) => string;
		caption: string;
	}

	let {
		statements,
		label,
		context = {},
		own = [],
		tiles
	}: {
		statements: RideStatement[];
		label: string;
		context?: Partial<Record<RideStatement['kind'], SparkContext>>;
		// Kinds the caller tiles in `tiles`; their sheet stays here (`open` shows it, `has` says if one exists).
		own?: RideStatement['kind'][];
		tiles?: Snippet<
			[
				{
					open: (kind: RideStatement['kind']) => void;
					has: (kind: RideStatement['kind']) => boolean;
				}
			]
		>;
	} = $props();

	// Same-kind neighbours share one card: three cards headed alike (wind, hills, heat) read as a repetition bug.
	let groups = $derived.by(() => {
		const out: { kind: RideStatement['kind']; items: RideStatement[] }[] = [];
		for (const statement of statements) {
			const open = out.at(-1);
			if (open?.kind === statement.kind) open.items.push(statement);
			else out.push({ kind: statement.kind, items: [statement] });
		}
		return out;
	});

	// Every item's metric on one line; groups without one (hints, comparison) show only their question.
	function summaryOf(group: (typeof groups)[number]): string | null {
		const metrics = group.items.map((s) => s.metric).filter((m): m is string => !!m);
		return metrics.length > 0 ? metrics.join(' · ') : null;
	}

	// The figures behind summaryOf's text, if the backend reduced them to one or two; else the text stands.
	function metricsOf(group: (typeof groups)[number]) {
		return group.items.flatMap((s) => s.metrics ?? []);
	}

	// A fill only where a tile is a status (missing prerequisite: warning, record: success), with its word.
	const statusOf: Partial<Record<RideStatement['kind'], { status: string; word: string }>> = {
		milestone: { status: 'success', word: 'Rekord' },
		hint_profile: { status: 'warning', word: 'fehlt' },
		hint_history: { status: 'warning', word: 'fehlt' }
	};

	// A sentence needs two columns; figures say themselves how much they need.
	function spanOf(group: (typeof groups)[number]) {
		const metrics = metricsOf(group);
		return metrics.length > 0 ? tileSpan(metrics) : 'wide';
	}

	let activeGroup: (typeof groups)[number] | null = $state(null);

	const sheetFor = {
		open: (kind: RideStatement['kind']) =>
			(activeGroup = groups.find((g) => g.kind === kind) ?? null),
		has: (kind: RideStatement['kind']) => groups.some((g) => g.kind === kind)
	};

	function closeDetail() {
		activeGroup = null;
	}
</script>

{#if groups.length > 0 || tiles}
	<!-- Tiles that open are one tab stop; the arrows move among them (Rekta grid()). -->
	<section class="rk-tiles story" aria-label={label} {@attach fromAction(grid)}>
		{@render tiles?.(sheetFor)}
		{#each groups.filter((g) => !own.includes(g.kind)) as group, i (i)}
			{const status = $derived(statusOf[group.kind])}
			{const metrics = $derived(metricsOf(group))}
			{const span = $derived(spanOf(group))}
			<button
				type="button"
				class={['rk-tile', { 'rk-w2': span !== 'one', tall: span === 'tall' }]}
				data-status={status?.status}
				style="--rk-i: {i}"
				onclick={() => (activeGroup = group)}
			>
				{#if status}<span class="rk-tile-word">{status.word}</span>{/if}
				<span class="rk-kicker">{statementLabel[group.kind]}</span>
				{#if metrics.length > 0}
					<span class="figures">
						{#each metrics as m, j (j)}
							<span class="rk-stat">
								<b>
									{m.value}{#if m.unit}<small>{m.unit}</small>{/if}
								</b>
								{#if m.label}<span>{m.label}</span>{/if}
							</span>
						{/each}
					</span>
				{:else if summaryOf(group)}
					<span class="rk-tile-msg">{summaryOf(group)}</span>
				{/if}
			</button>
		{/each}
	</section>
{/if}

{#if activeGroup}
	{const group = $derived(activeGroup)}
	{const metrics = $derived(metricsOf(group))}
	{const spark = $derived(context[group.kind])}
	<Sheet title={statementLabel[group.kind]} onClose={closeDetail}>
		{#if metrics.length > 0}
			<div class="rk-tiles detail-stats">
				{#each metrics as m, i (i)}
					<div class={['rk-tile', tileSpan([m]) !== 'one' && 'rk-w2']} style="--rk-i: {i}">
						<span class="rk-stat">
							<b>
								{m.value}{#if m.unit}<small>{m.unit}</small>{/if}
							</b>
							<span>{m.label}</span>
						</span>
					</div>
				{/each}
			</div>
		{/if}
		{#if spark}
			<div class="detail-chart">
				<LineChart
					xValues={spark.xValues}
					series={spark.series}
					xFormat={spark.xFormat}
					yFormat={spark.yFormat ?? ((v) => String(Math.round(v)))}
					ariaLabel={spark.caption}
					height={72}
					bare
				/>
			</div>
			<p class="rk-facts detail-caption">{spark.caption}</p>
		{/if}
		<!-- The sheet's title names the question, so no kicker repeats it. -->
		{#each group.items as statement, j (j)}
			<div class="rk-statement">
				<p>{statement.text}</p>
				{#if metrics.length === 0 && statement.metric}
					<p class="rk-facts">{statement.metric}</p>
				{/if}
			</div>
		{/each}
		{#if group.kind === 'hint_profile' || group.kind === 'estimate'}
			<a class="detail-action" href={resolve('/(app)/profile')}> Werte im Profil eintragen </a>
		{/if}
	</Sheet>
{/if}

<style>
	.story {
		margin-bottom: var(--rk-space-l);
	}

	.figures {
		display: flex;
		flex-wrap: wrap;
		gap: var(--rk-space-s) var(--rk-space-l);
	}

	/* Two rows only where Rekta fixes a row's height; on a phone the row grows by itself. */
	@media (min-width: 760px) and (min-height: 481px) {
		.tall {
			grid-row: span 2;
		}
	}

	.detail-stats {
		margin-bottom: var(--rk-space-m);
	}

	.detail-caption {
		margin-bottom: var(--rk-space-m);
	}

	.detail-action {
		display: inline-block;
		margin-top: var(--rk-space-m);
	}
</style>
