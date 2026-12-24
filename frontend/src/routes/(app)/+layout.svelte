<script lang="ts">
	import { fromAction } from 'svelte/attachments';
	import { onMount } from 'svelte';
	import { afterNavigate, goto, onNavigate, snapshot } from '$app/navigation';
	import { resolve } from '$app/paths';
	import { page } from '$app/state';
	import { whoAmI, logout } from '#lib/webauthn.ts';
	import Palette, { type PaletteEntry } from '#lib/components/Palette.svelte';
	import {
		appbar,
		keys,
		prefs,
		scrollState,
		strip,
		toaster,
		turn,
		type ScrollRestore,
		type ScrollState
	} from '#lib/rekta/rekta.js';
	import { setToaster } from '#lib/toast.ts';
	import { carried } from '#lib/carried.svelte.ts';
	import { compare } from '#lib/compare.svelte.ts';
	import Loading from '#lib/components/Loading.svelte';

	let { children } = $props();

	let authState: 'checking' | 'authed' = $state('checking');

	onMount(async () => {
		const me = await whoAmI();
		if (!me) {
			await goto(resolve('/login'));
			return;
		}
		authState = 'authed';
	});

	async function handleLogout() {
		await logout();
		await goto(resolve('/login'));
	}

	// The top places; one whose only title is the pivot gets .rk-place-name, shown while the pivot steps aside.
	const places = [
		{ href: resolve('/(app)'), label: 'Start', icon: 'M3 9.5 10 3.5l7 6M5 8v9h10V8' },
		{
			href: resolve('/(app)/rides'),
			label: 'Fahrten',
			icon: 'M3 5h14M3 10h14M3 15h14',
			placeName: true
		},
		{
			href: resolve('/(app)/profile'),
			label: 'Profil',
			icon: 'M13.5 7a3.5 3.5 0 1 1-7 0 3.5 3.5 0 0 1 7 0M3.5 17a6.5 6.5 0 0 1 13 0'
		}
	];
	const parentOf: Record<string, (typeof places)[number]> = {
		'/(app)/rides/[id]': places[1],
		'/(app)/rides/vergleich': places[1],
		'/(app)/rueckblick': places[0],
		'/(app)/glossar': places[0],
		'/(app)/upload': places[0],
		'/(app)/raeder': places[2],
		'/(app)/vergleich': places[2]
	};
	let isTop = $derived(places.some((p) => p.href === page.url.pathname));
	let parent = $derived(page.route.id ? parentOf[page.route.id] : undefined);
	// The place you are in; below a place (a detail), the place it belongs to.
	let here = $derived(places.find((p) => p.href === page.url.pathname) ?? parent);

	// "Back stays in the app": after a cold entry on a deep link, back goes to the parent instead of leaving.
	let depth = 0;
	afterNavigate((nav) => {
		if (nav.type === 'popstate') depth += nav.delta;
		// The first load ('enter') is an arrival, not a step.
		else if (nav.type !== 'enter') depth++;
	});
	function back() {
		if (depth > 0) history.back();
		else if (parent) goto(parent.href);
	}

	// A change of place glides sideways; between two top places only the content moves, the pivot stays.
	let placeEl: HTMLElement | undefined = $state();
	let contentEl: HTMLElement | undefined = $state();
	// SvelteKit still shows a place you have already left again, so the next change waits until that one is through.
	let through: Promise<unknown> = Promise.resolve();
	onNavigate((nav) => {
		const before = through;
		through = nav.complete.catch(() => {});
		restoring?.cancel();
		carried.title = '';
		const from = nav.from?.url.pathname;
		const to = nav.to?.url.pathname;
		if (nav.willUnload || !from || !to || from === to) return before.then(() => {});
		const order = (path: string) => places.findIndex((p) => p.href === path);
		const stripStays =
			order(from) >= 0 &&
			order(to) >= 0 &&
			!document.documentElement.hasAttribute('data-rk-places');
		const el = stripStays ? contentEl : placeEl;
		if (!el) return before.then(() => {});
		const back =
			nav.type === 'popstate'
				? (nav.delta ?? 0) < 0
				: order(from) >= 0 && order(to) >= 0 && order(to) < order(from);
		// Safari does not focus a tapped link, so the click itself says which one it was.
		const active =
			nav.type === 'link' ? (nav.event.target as Element).closest('a') : document.activeElement;
		const pressed = active instanceof HTMLElement && el.contains(active) ? active : null;
		// The name you pressed travels into the title of the place it opens.
		const name = pressed?.querySelector('[data-rk-carry]') ?? null;
		carried.title = name?.textContent.trim() ?? '';
		const left = turn.leave(el, { back, pressed, carry: name });
		return Promise.all([left, before]).then(
			() => () => turn.enter(el, { back, carry: name && el.querySelector('.rk-title') })
		);
	});

	// Back restores the panorama sections' scroll too (unknown to SvelteKit), once their data has loaded.
	let restoring: ScrollRestore | undefined;
	snapshot<ScrollState | undefined>({
		capture: () => (placeEl ? scrollState(placeEl).capture() : undefined),
		restore: (s) =>
			requestAnimationFrame(() => {
				if (placeEl) restoring = scrollState(placeEl).restore(s);
			})
	});

	// Escape goes back a place once nothing inner (a sheet, the palette, a text field) wants it.
	onMount(() =>
		keys.on(10, (e) => {
			if (e.key !== 'Escape' || !parent || !keys.escapeIsFree(e)) return false;
			back();
			return true;
		})
	);

	// Mounted outside the place, so a toast outlives the view that raised it.
	function toastRegion(el: HTMLElement) {
		const t = toaster(el);
		setToaster(t);
		return {
			destroy() {
				setToaster(null);
				t.destroy();
			}
		};
	}

	const paletteEntries: PaletteEntry[] = [
		...places.map((p) => ({ ...p, group: 'Orte' })),
		{ label: 'Räder', group: 'Orte', href: resolve('/(app)/raeder'), keywords: 'fahrrad kette' },
		{ label: 'Jahresrückblick', group: 'Orte', href: resolve('/(app)/rueckblick') },
		{ label: 'Vergleich mit anderen', group: 'Orte', href: resolve('/(app)/vergleich') },
		{ label: 'Glossar', group: 'Orte', href: resolve('/(app)/glossar'), keywords: 'begriffe' },
		{
			label: 'Fahrt hochladen',
			group: 'Befehle',
			href: resolve('/(app)/upload'),
			keywords: 'upload fit'
		},
		{ label: 'Abmelden', group: 'Befehle', run: handleLogout, keywords: 'logout' },
		// Rekta's own switches (prefs), remembered in this browser.
		...(
			[
				['hell', 'light'],
				['dunkel', 'dark'],
				['wie das System', 'system']
			] as const
		).map(([word, value]) => ({
			label: `Darstellung: ${word}`,
			group: 'Einstellungen',
			keywords: 'theme farben modus',
			run: () => prefs.set('theme', value)
		})),
		...(
			[
				['aus', 'off'],
				['an', 'on'],
				['wie das System', 'system']
			] as const
		).map(([word, value]) => ({
			label: `Bewegung: ${word}`,
			group: 'Einstellungen',
			keywords: 'animation motion',
			run: () => prefs.set('motion', value)
		})),
		// More contrast: every text at 7:1, for a phone read in the sun.
		...(
			[
				['mehr', 'more'],
				['normal', 'normal'],
				['wie das System', 'system']
			] as const
		).map(([word, value]) => ({
			label: `Kontrast: ${word}`,
			group: 'Einstellungen',
			keywords: 'contrast lesbarkeit sonne',
			run: () => prefs.set('contrast', value)
		}))
	];
</script>

{#if authState === 'checking'}
	<Loading shape="tiles" />
{:else if authState === 'authed'}
	<main class="rk-place" bind:this={placeEl}>
		{#if isTop}
			<nav class="rk-pivot rk-pivot--nav" aria-label="Orte" {@attach fromAction(strip)}>
				{#each places as p (p.href)}
					<a href={p.href} aria-current={page.url.pathname === p.href ? 'page' : undefined}>
						{p.label}
					</a>
				{/each}
			</nav>
			{#if here?.placeName}
				<h1 class="rk-place-name">{here.label}</h1>
			{/if}
		{/if}
		<div class="content" bind:this={contentEl}>
			{#if parent}
				<a class="rk-crumb" href={parent.href}>
					<svg viewBox="0 0 20 20" aria-hidden="true"><path d="M11 4 5 10l6 6M5 10h11" /></svg>
					{parent.label}
				</a>
			{/if}
			{@render children()}
		</div>
	</main>

	<div class="rk-toasts" role="status" aria-atomic="false" {@attach fromAction(toastRegion)}></div>

	<!-- appbar(): on a phone, with the places in the bar, every command is in "mehr"; wider, what won't fit. -->
	<div class="rk-appbar" role="region" aria-label="App-Leiste" {@attach fromAction(appbar)}>
		{#if parent}
			<button class="rk-ab rk-ab-back" type="button" onclick={back}>
				<svg viewBox="0 0 20 20" aria-hidden="true"><path d="M11 4 5 10l6 6M5 10h11" /></svg>
				<span>zurück</span>
			</button>
		{/if}
		<nav class="rk-ab-places" aria-label="Orte">
			{#each places as p (p.href)}
				<a class="rk-ab" href={p.href} aria-current={here === p ? 'page' : undefined}>
					<svg viewBox="0 0 20 20" aria-hidden="true"><path d={p.icon} /></svg>
					<span>{p.label.toLowerCase()}</span>
				</a>
			{/each}
		</nav>
		<button
			class="rk-ab goto"
			type="button"
			popovertarget="palette"
			aria-expanded="false"
			aria-label="gehe zu"
			aria-keyshortcuts="Control+K Meta+K"
		>
			<svg viewBox="0 0 20 20" aria-hidden="true">
				<circle cx="9" cy="9" r="5.5" /><path d="m13 13 4 4" />
			</svg>
			<span>gehe zu</span>
			<span class="rk-key rk-ab-k" aria-hidden="true">Strg+K</span>
		</button>
		<a class="rk-ab" href={resolve('/(app)/upload')}>
			<svg viewBox="0 0 20 20" aria-hidden="true"><path d="M10 13V3M6 7l4-4 4 4M4 16h12" /></svg>
			<span>hochladen</span>
		</a>
		<button class="rk-ab rk-ab-more" type="button" hidden>
			<svg viewBox="0 0 20 20" aria-hidden="true">
				<path d="M3 9h2v2H3zM9 9h2v2H9zM15 9h2v2h-2z" fill="currentColor" stroke="none" />
			</svg>
			<span>mehr</span>
		</button>
		<div class="rk-ab-selection">
			<span class="rk-ab-count" role="status"></span>
			{#if compare.ids.length === 2}
				<a
					class="rk-ab"
					href="{resolve('/(app)/rides/vergleich')}?a={compare.ids[0]}&b={compare.ids[1]}"
				>
					vergleichen
				</a>
			{:else}
				<span class="rk-meta">Tipp noch eine an.</span>
			{/if}
			<button class="rk-ab" type="button" data-rk-clear>fertig</button>
		</div>
	</div>

	<Palette entries={paletteEntries} />
{/if}

<style>
	/* Flush left at every place, never centred (Rekta); lists and forms keep a readable measure. */
	.content {
		max-width: 64rem;
		padding: var(--rk-space-m) var(--rk-space-m)
			calc(var(--rk-appbar-height) + env(safe-area-inset-bottom) + var(--rk-space-l));
	}

	@media (min-width: 760px) and (min-height: 481px) {
		.content {
			padding-inline: var(--rk-space-xl);
		}
	}

	/* A panorama brings its own side padding; sideways its sections scroll on their own, the page does not. */
	main:has(> .content > :global(.rk-panorama)) > .content {
		max-width: none;
		padding-inline: 0;
	}

	@media (min-width: 760px) and (min-height: 481px) {
		main:has(> .content > :global(.rk-panorama)) {
			display: flex;
			flex-direction: column;
			height: calc(100dvh - var(--rk-appbar-height) - env(safe-area-inset-bottom));
		}

		main:has(> .content > :global(.rk-panorama)) > .content {
			display: flex;
			flex: 1 1 auto;
			flex-direction: column;
			min-height: 0;
			padding-block: 0;
		}

		.content > :global(.rk-panorama) {
			flex: 1 1 auto;
		}
	}

	/* No live status in WFF's bar, so the commands push themselves to the end. */
	.goto {
		margin-inline-start: auto;
	}

	a.rk-ab {
		text-decoration: none;
	}
</style>
