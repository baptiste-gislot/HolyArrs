<script lang="ts">
	// Missing subtitles on a phone: one row for each movie or show, artwork and name only.
	// A tap opens a card with what it misses, by language or by episode, Search and the way to its page.
	import { onMount, tick } from 'svelte';
	import { SvelteSet } from 'svelte/reactivity';
	import Poster from '#lib/ui/Poster.svelte';
	import Button from '#lib/ui/Button.svelte';
	import EmptyState from '#lib/ui/EmptyState.svelte';
	import IconButton from '#lib/ui/IconButton.svelte';
	import LoadError from '#lib/ui/LoadError.svelte';
	import PageLoader from '#lib/ui/PageLoader.svelte';
	import Sheet from '#lib/ui/Sheet.svelte';
	import { titleArtOf } from '#lib/mediafiles/index.ts';
	import { api, message } from '#lib/core/api.ts';
	import { to } from '#lib/core/paths.ts';
	import { dateTime } from '#lib/core/format.ts';
	import { plainReason } from '#lib/core/plain.ts';
	import { appLocale, t } from '#lib/core/i18n/i18n.svelte.ts';
	import type { MissingTitles } from './missing-titles.svelte.ts';
	import { missingByItem, missingCode, missingName, missingQuery, missingWords, titlesFor, wantLabel, type Language, type MissingRow, type MissingTitle } from './api.ts';

	let { store, kind, language, title, langs, onsearch, onepisode }: {
		store: MissingTitles;
		/** The filters picked above the list. */
		kind: string;
		language: string;
		title: number;
		langs: Language[];
		/** Searches everything this movie or show misses. */
		onsearch: (id: number) => void;
		onepisode: (r: MissingRow) => Promise<void>;
	} = $props();

	const STEP = 100;
	let most = $state(STEP);
	const found = $derived(titlesFor(store.list, kind, language).filter((x) => !title || x.id === title));
	const shown = $derived(found.slice(0, most));
	let list = $state<HTMLElement>();
	onMount(() => void (store.loaded || store.read()));
	$effect(() => {
		void [kind, language, title];
		most = STEP;
	});

	let art = $state.raw<Map<number, string>>(new Map());
	$effect(() => {
		let gone = false;
		void titleArtOf(shown.map((x) => x.id)).then((m) => {
			if (!gone) art = m;
		});
		return () => (gone = true);
	});

	// The card: its rows are read when it opens, and again after a subtitle was found or a search ended.
	let open = $state(false);
	let card = $state.raw<MissingTitle>();
	let rows = $state.raw<MissingRow[]>();
	let total = $state(0);
	let failed = $state('');
	let place = 0;
	const asking = new SvelteSet<number>();
	const unique = (l: string[]) => [...new Set(l)].join(', ');
	const label = (r: MissingRow) => wantLabel({ language: r.language, hearing_impaired: r.hearing_impaired ? 'hi' : 'normal', forced: r.forced }, langs);
	const why = (r: MissingRow) => missingWords(r, dateTime);
	// A movie's languages, each different answer once: two versions often give the same one.
	const languages = $derived([...new Map((rows ?? []).map((r) => [label(r) + why(r), r])).values()]);
	// A show's episodes; languages with the same answer share a line.
	const episodes = $derived(missingByItem(rows ?? []).map((e) => ({
		row: e[0],
		langs: unique(e.map(label)),
		lines: [...new Set(e.map(why))].map((w) => `${unique(e.filter((r) => why(r) === w).map(label))} · ${w}`)
	})));

	async function readCard() {
		const id = card?.id ?? 0;
		try {
			const r = await api.get<{ missing: MissingRow[]; total: number }>('/subtitles/missing?' + missingQuery({ language, kind, title: id }, 500, 0) + '&titles=0');
			if (card?.id !== id) return;
			rows = r.missing;
			total = r.total;
			failed = '';
			if (rows.length) return;
			// Its last subtitle was found: the list does not wait for its turn.
			open = false;
			void store.read();
		} catch (e) {
			if (card?.id === id && !rows) failed = message(e);
		}
	}
	function show(x: MissingTitle, at: number) {
		card = x;
		place = at;
		shut = false;
		rows = undefined;
		failed = '';
		open = true;
		void readCard();
	}
	function search() {
		open = false;
		if (card) onsearch(card.id);
	}
	async function searchEpisode(r: MissingRow) {
		if (asking.has(r.item_id)) return;
		asking.add(r.item_id);
		await onepisode(r);
		asking.delete(r.item_id);
	}
	// The card gives the focus back to its row. When that row leaves the list, now or a moment later, it goes to the one in its place.
	let shut = $state(false);
	$effect(() => {
		if (!shut || found.some((x) => x.id === card?.id)) return;
		shut = false;
		void tick().then(() => {
			if (document.activeElement !== document.body) return;
			[...(list?.querySelectorAll('button') ?? [])].slice(0, place + 1).at(-1)?.focus({ preventScroll: true });
		});
	});

	/** Reads the open card again; the list has its own pace. */
	export function refresh() {
		if (open) void readCard();
	}
</script>

<PageLoader loading={!store.loaded && !store.failed} label={t('library.missingSubs.loading')}>
	{#if !store.loaded}
		<LoadError hasData={false} message={plainReason(store.failed).text} onretry={() => store.read()} />
	{:else if !found.length}
		<EmptyState compact icon="subtitle" title={t('library.copies.nothingMatches')} />
	{:else}
		<ul bind:this={list} class="tp-sheet" aria-label={t('library.missingSubs.title')}>
			{#each shown as x, i (x.id)}
				<li>
					<button type="button" aria-haspopup="dialog" onclick={() => show(x, i)} data-testid="missing-title">
						<span class="art" style="--poster-ratio: 2 / 3"><Poster src={art.get(x.id)} name={x.name} /></span>
						<span class="nm" dir="auto">{x.name}</span>
					</button>
				</li>
			{/each}
		</ul>
		{#if found.length > most}<div class="more"><Button onclick={() => (most += STEP)}>{t('downloads.hf.showMore')}</Button></div>{/if}
	{/if}
</PageLoader>

<Sheet bind:open title={card?.name ?? ''} description={card?.year ? String(card.year) : undefined} onclose={() => (shut = true)}>
	{#if failed}
		<LoadError hasData={false} message={plainReason(failed).text} onretry={readCard} />
	{:else if card}
		<div class="mc" data-testid="missing-card">
			<div class="top">
				<span class="big" style="--poster-ratio: 2 / 3"><Poster src={art.get(card.id)} name={card.name} /></span>
				{#if !rows}
					<p class="soft">{t('ui.pageLoader.loading')}</p>
				{:else if card.kind === 'movie'}
					<ul class="langs">
						{#each languages as r (label(r) + why(r))}<li><b>{label(r)}</b><span>{why(r)}</span></li>{/each}
					</ul>
				{:else}
					<ul class="langs"><li><b>{t('library.missingSubs.count', { n: total.toLocaleString(appLocale()) })}</b><span>{unique(rows.map(label))}</span></li></ul>
				{/if}
			</div>
			{#if rows && card.kind !== 'movie'}
				<ul class="eps">
					{#each episodes as e (e.row.item_id)}
						<li>
							<span class="ep"><b>{missingCode(e.row)}</b>{#each e.lines as l (l)}<span>{l}</span>{/each}</span>
							<IconButton icon="search" size="lg" tooltip={false} aria-busy={asking.has(e.row.item_id)} label={t('library.missingSubs.searchFor', { language: e.langs, name: missingName(e.row) })} onclick={() => searchEpisode(e.row)} data-testid="missing-search-episode" />
						</li>
					{/each}
				</ul>
				{#if total > rows.length}<p class="soft">{t('library.copies.range', { from: 1, to: rows.length, total })}</p>{/if}
			{/if}
		</div>
	{/if}
	{#snippet footer()}
		<div class="acts">
			<Button href={to(`/library/${card?.id}`)}>{t(card?.kind === 'movie' ? 'discover.calWindow.goToMovie' : 'discover.calWindow.goToShow')}</Button>
			<Button variant="primary" icon="search" onclick={search} data-testid="missing-search">{t('mediafiles.dialogs.search')}</Button>
		</div>
	{/snippet}
</Sheet>

<style>
	ul { margin: 0; padding: 0; list-style: none; }
	/* Every row is built the same: artwork and one line. Only larger text set in the browser makes it grow. */
	.tp-sheet button { display: flex; align-items: center; gap: 12px; width: 100%; min-height: 64px; padding: 8px 14px; border: 0; background: none; color: var(--text); font: inherit; text-align: start; cursor: pointer; }
	.tp-sheet button:active { background: color-mix(in srgb, var(--text) 5%, transparent); }
	.tp-sheet button:focus-visible { outline: 2px solid color-mix(in srgb, var(--text, #fff) 35%, transparent); outline-offset: -2px; box-shadow: none; }
	.tp-sheet > li + li { background: linear-gradient(var(--line), var(--line)) no-repeat top / calc(100% - 28px) 1px; }
	.art { flex: none; width: 32px; border-radius: calc(5px * var(--radius-scale, 1)); overflow: hidden; box-shadow: 0 0 0 1px var(--line); }
	/* The size follows the phone's width, so a name of some 48 letters fits on its line; the card shows a longer one whole. */
	.nm { min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; font: 600 clamp(11px, 3.1vw, 13px)/1.3 var(--font-ui); letter-spacing: -0.01em; }
	.more { display: flex; justify-content: center; margin-top: 14px; }

	.top { display: flex; align-items: flex-start; gap: 18px; }
	.big { flex: none; width: 104px; border-radius: calc(10px * var(--radius-scale, 1)); overflow: hidden; box-shadow: 0 0 0 1px var(--line); }
	.langs { display: grid; gap: 14px; min-width: 0; padding-top: 4px; }
	.langs li, .ep { display: grid; gap: 2px; min-width: 0; }
	.mc b { font: 600 15px/1.3 var(--font-ui); font-variant-numeric: tabular-nums; }
	.mc li span, .soft { margin: 0; color: var(--text-muted); font: var(--t-footnote); }
	.eps { margin-top: 18px; }
	.eps li { display: flex; align-items: center; gap: 12px; min-height: 60px; padding-block: 8px; border-top: 1px solid var(--line); }
	.eps .ep { flex: 1; color: var(--text); }
	.acts { display: grid; grid-template-columns: 1fr 1fr; gap: 10px; width: 100%; }
</style>
