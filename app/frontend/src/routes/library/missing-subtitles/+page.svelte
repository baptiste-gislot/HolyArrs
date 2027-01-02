<script lang="ts">
	import PageLoader from '#lib/ui/PageLoader.svelte';
	import Poster from '#lib/ui/Poster.svelte';
	import Button from '#lib/ui/Button.svelte';
	import Icon from '#lib/ui/Icon.svelte';
	import EmptyState from '#lib/ui/EmptyState.svelte';
	import LoadError from '#lib/ui/LoadError.svelte';
	import ProgressBar from '#lib/ui/ProgressBar.svelte';
	import { titleArtOf, pager, LibraryToolPage } from '#lib/mediafiles/index.ts';
	import { jobsDone, langChoices, langName, missingName, missingQuery, missingWords, wantLabel, MissingList, MissingTitles, TitleFilter, type Language, type MissingRow } from '#lib/subtitles/index.ts';
	import { onMount } from 'svelte';
	import { MediaQuery } from 'svelte/reactivity';
	import { page } from '$app/state';
	import { goto } from '$app/navigation';
	import { to } from '#lib/core/paths.ts';
	import { api, message } from '#lib/core/api.ts';
	import { dateTime } from '#lib/core/format.ts';
	import { live } from '#lib/core/live.svelte.ts';
	import { toasts } from '#lib/core/toasts.svelte.ts';
	import { plainReason } from '#lib/core/plain.ts';
	import { appLocale, t as tr } from '#lib/core/i18n/i18n.svelte.ts';

	// Missing subtitles: every movie and episode missing a wished subtitle.

	const limit = 100;
	let rows = $state<MissingRow[]>([]);
	let langs = $state<Language[]>([]);
	let total = $state(0);
	let offset = $state(0);
	let loaded = $state(false);
	let error = $state('');
	let searchingRow = $state(0);
	// A phone gets artwork and names, and a card for the rest. The width is the one in the style below.
	const phone = new MediaQuery('(max-width: 639px)');
	const titles = new MissingTitles();
	let phoneList = $state<ReturnType<typeof MissingList>>();

	let language = $state(page.url.searchParams.get('language') ?? '');
	let kind = $state(page.url.searchParams.get('kind') ?? '');
	let title = $state(Number(page.url.searchParams.get('title')) || 0);
	const pages = $derived(pager(total, limit, offset));

	// Search all: the Jobs it queued and how far they are.
	let jobIds = $state<number[]>([]);
	let jobStates = $state<Record<number, string>>({});
	let searchAllPending = $state(false);
	const done = $derived(jobsDone(jobIds, jobStates));
	const running = $derived(jobIds.length > 0 && done < jobIds.length);
	const searchAllBusy = $derived(searchAllPending || running);

	const rowsQuery = () => missingQuery({ language, kind, title }, limit, offset);
	async function load() {
		const asked = rowsQuery();
		// After two quick filter changes the older answer can come last: it is not for the filters on screen.
		const old = () => asked !== rowsQuery();
		try {
			const r = await api.get<{ missing: MissingRow[]; total: number }>(
				'/subtitles/missing?' + asked + '&titles=0'
			);
			if (old()) return;
			rows = r.missing;
			const named = r.missing.find((x) => x.title_id === title);
			if (named) seen = named;
			total = r.total;
			error = '';
		} catch (e) {
			if (!old()) error = message(e);
		} finally {
			if (!old()) loaded = true;
		}
	}

	// The title filter reads its own list; the rows name the chosen title once they are in.
	let titleFilter = $state<ReturnType<typeof TitleFilter>>();
	const chosenName = $derived(loaded ? (rows.find((r) => r.title_id === title)?.title ?? '') : undefined);

	function filter() {
		offset = 0;
		const q = new URLSearchParams();
		if (language) q.set('language', language);
		if (kind) q.set('kind', kind);
		if (title) q.set('title', String(title));
		const s = q.toString();
		void goto(to('/library/missing-subtitles') + (s ? `?${s}` : ''), { replace: true, reset: false });
		void load();
	}

	// A chosen title of the other kind would leave the page empty. Its last row is kept for when a filter hides them all;
	// on a page that never had one, the title box knows the kind.
	let seen: MissingRow | undefined;
	function pickKind() {
		const chosen = rows.find((r) => r.title_id === title)?.kind ?? (seen?.title_id === title ? seen.kind : undefined);
		if (kind && (chosen ? chosen !== kind : titleFilter?.otherKind(kind))) title = 0;
		filter();
	}

	async function poll() {
		if (!running) return;
		try {
			const r = await api.get<{ jobs: { ID: number; State: string }[] }>('/jobs?limit=200');
			for (const j of r.jobs) if (jobIds.includes(j.ID)) jobStates[j.ID] = j.State;
		} catch {
			// The next tick tries again.
		}
	}

	// Posters for the rows on screen, read for those titles only.
	let art = $state<Map<number, string>>(new Map());
	let artAsk = 0;
	$effect(() => {
		const ask = ++artAsk;
		void titleArtOf(phone.current ? [] : rows.map((r) => r.title_id)).then((m) => {
			if (ask === artAsk) art = m;
		});
	});
	onMount(() => {
		void load();
		api.get<{ languages: Language[] }>('/subtitles/languages').then((r) => (langs = r.languages), () => {});
		let timer: ReturnType<typeof setTimeout> | undefined;
		// The title list, once read, can change with the rows.
		const soon = () => {
			clearTimeout(timer);
			timer = setTimeout(() => {
				void load();
				phoneList?.refresh();
			}, 500);
			titles.soon();
		};
		const tick = setInterval(poll, 3000);
		const offs = [
			live.on('job', (d) => {
				const j = d as { id?: number; state?: string };
				if (j?.id && jobIds.includes(j.id) && j.state) {
					jobStates[j.id] = j.state;
					if (['done', 'failed', 'cancelled'].includes(j.state)) soon();
				}
			}),
			live.on('event', (d) => {
				if (String((d as { Kind?: string })?.Kind).startsWith('subtitle_')) soon();
			}),
			live.on('resync', soon)
		];
		return () => {
			titles.stop();
			clearTimeout(timer);
			clearInterval(tick);
			offs.forEach((off) => off());
		};
	});

	const searchAll = () => searchTitle(title);
	// Everything the filters show, or one movie or show of it. The ones of a search that still runs stay counted.
	async function searchTitle(id: number) {
		if (searchAllPending) return;
		searchAllPending = true;
		try {
			const body: Record<string, unknown> = {};
			if (language) body.language = language;
			if (kind) body.kind = kind;
			if (id) body.title_id = id;
			const r = await api.post<{ queued: number; job_ids: number[] }>('/subtitles/missing/search', body);
			if (!running) {
				jobIds = [];
				jobStates = {};
			}
			for (const j of r.job_ids ?? []) if (!jobIds.includes(j)) jobIds.push(j);
			toasts.push(tr('shows.sheet.searchingSubs'), 'info', { body: tr('mediafiles.unit.file.' + (r.queued === 1 ? 'one' : 'other'), { n: r.queued }) });
		} catch (e) {
			toasts.push(tr('mediafiles.title.startFailed'), 'fail', { body: message(e) });
		} finally {
			searchAllPending = false;
		}
	}

	async function searchOne(r: MissingRow, what: object = { file_id: r.file_id }) {
		searchingRow = r.file_id;
		try {
			const q = await api.post<{ job_ids: number[] }>('/subtitles/search', what);
			toasts.push(tr('shows.sheet.searchingSubs'), 'info', { body: missingName(r) });
			for (const id of q.job_ids ?? []) if (!jobIds.includes(id)) jobIds.push(id);
		} catch (e) {
			toasts.push(tr('mediafiles.title.startFailed'), 'fail', { body: message(e) });
		} finally {
			searchingRow = 0;
		}
	}

	function go(off: number | null) {
		if (off === null) return;
		offset = off;
		void load();
	}
</script>

<svelte:head><title>{tr('library.missingSubs.title')} · HolyArrs</title></svelte:head>

<LibraryToolPage title={tr('library.missingSubs.title')} count={loaded && !error ? tr('library.missingSubs.count', { n: total.toLocaleString(appLocale()) }) : ''}>
	{#snippet bar()}
		<span class="tp-cap pick">
			<span class="name" aria-hidden="true"><span>{language ? langName(language, langs) : tr('library.missingSubs.language')}</span><Icon name="chevronDown" size={14} stroke={3} /></span>
			<select class="lang" aria-label={tr('library.missingSubs.language')} bind:value={language} onchange={filter}>
				<option value="">{tr('library.missingSubs.every')}</option>
				{#each langChoices(langs) as l (l.code)}<option value={l.code}>{l.name}</option>{/each}
			</select>
		</span>
		<span class="tp-cap pick">
			<span class="name" aria-hidden="true"><span>{tr(kind === 'movie' ? 'mediafiles.kinds.movie' : kind ? 'shows.list.episodes' : 'library.missingSubs.kind')}</span><Icon name="chevronDown" size={14} stroke={3} /></span>
			<select aria-label={tr('library.missingSubs.kind')} bind:value={kind} onchange={pickKind}>
				<option value="">{tr('library.missingSubs.both')}</option>
				<option value="movie">{tr('mediafiles.kinds.movie')}</option>
				<option value="episode">{tr('shows.list.episodes')}</option>
			</select>
		</span>
		<span class="tp-cap pick">
			<TitleFilter bind:this={titleFilter} store={titles} value={title} short={tr('mediafiles.list.title')} name={chosenName} {kind} {language} onchoose={(id) => {
				title = id;
				filter();
			}} />
		</span>
		<span class="tp-gap"></span>
		<span class="tp-cap go">
			<Button variant="primary" icon="search" onclick={searchAll} disabled={total === 0} busy={searchAllBusy} data-testid="search-all-subtitles">{tr('library.missingSubs.searchAll')}</Button>
		</span>
	{/snippet}

	{#if jobIds.length}
		<div class="tp-sheet tp-pad progress" aria-live="polite" data-testid="search-all-progress">
			<ProgressBar value={(done / jobIds.length) * 100} label={tr('library.missingSubs.done')} />
			<p class="tp-note">{running ? tr('library.missingSubs.searched', { done: done.toLocaleString(appLocale()), total: jobIds.length.toLocaleString(appLocale()) }) : tr(jobIds.length === 1 ? 'library.missingSubs.doneOne' : 'library.missingSubs.doneMany', { n: jobIds.length.toLocaleString(appLocale()) })}</p>
		</div>
	{/if}

	{#if error}
		<LoadError hasData={false} message={plainReason(error).text} onretry={load} />
	{:else}
	<PageLoader loading={!loaded} label={tr('library.missingSubs.loading')}>
	{#if total === 0}
		<EmptyState compact icon="subtitle" title={language || kind || title ? tr('library.copies.nothingMatches') : tr('mediafiles.list.nothingMissing')} />
	{:else}
		{#if phone.current}
			<MissingList bind:this={phoneList} store={titles} {kind} {language} {title} {langs} onsearch={searchTitle} onepisode={(r) => searchOne(r, { title_id: r.title_id, item_id: r.item_id })} />
		{:else}
		<div class="tp-sheet table-wrap">
			<table class="tp-table missing">
				<caption class="sr-only">{tr('library.missingSubs.caption')}</caption>
				<thead><tr><th scope="col">{tr('mediafiles.list.title')}</th><th scope="col">{tr('library.missingSubs.language')}</th><th scope="col">{tr('mediafiles.col.status')}</th><th scope="col"><span class="sr-only">{tr('mediafiles.dialogs.search')}</span></th></tr></thead>
				<tbody>
					{#each rows as r (r.file_id + r.language + String(r.forced))}
						<tr data-testid="missing-subtitle">
							<td><span class="tp-who"><span class="tp-art" style="--poster-ratio: 2 / 3"><Poster src={art.get(r.title_id)} name={missingName(r)} /></span><a href={to(`/library/${r.title_id}`)}>{missingName(r)}</a></span></td>
							<td data-testid="missing-language">{wantLabel({ language: r.language, hearing_impaired: r.hearing_impaired ? 'hi' : 'normal', forced: r.forced }, langs)}</td>
							<td class="status">{missingWords(r, dateTime)}</td>
							<td class="act">
								<Button
									icon="search"
									onclick={() => searchOne(r)}
									disabled={searchingRow === r.file_id}
									aria-label={tr('library.missingSubs.searchFor', { language: langName(r.language, langs), name: missingName(r) })}
									data-testid="missing-search">{tr('mediafiles.dialogs.search')}</Button
								>
							</td>
						</tr>
					{/each}
				</tbody>
			</table>
		</div>
		{/if}
		{#if !phone.current && (pages.prev !== null || pages.next !== null)}
			<nav class="tp-foot" aria-label={tr('mediafiles.releaseList.pages')}>
				<Button icon="chevronLeft" disabled={pages.prev === null} onclick={() => go(pages.prev)}>{tr('mediafiles.releaseList.back')}</Button>
				<span class="tp-note">{tr('library.copies.range', { from: pages.from, to: pages.to, total })}</span>
				<Button iconAfter="chevronRight" disabled={pages.next === null} onclick={() => go(pages.next)}>{tr('mediafiles.releaseList.more')}</Button>
			</nav>
		{/if}
	{/if}
	</PageLoader>
	{/if}
</LibraryToolPage>

<style>
	/* A set width: the language names arrive after the page and would otherwise widen the box and wrap the row. */
	.lang { width: 20ch; }
	.progress { display: grid; gap: 8px; }
	.table-wrap { overflow-x: auto; }
	.status { color: var(--text-muted); font: var(--t-footnote); }
	.act { width: 1%; text-align: right; white-space: nowrap; }
	.name { display: none; }
	@media (max-width: 639px) {
		/* One row: the three filters and Search all as its icon. Each filter draws its own short text over the real control,
		   which needs 16px on a phone and says "Movies and episodes" when it is not used. */
		:global(.tp-bar:has(> .pick)) { --topbar-ctl: 44px; --topbar-in: 36px; column-gap: 6px; }
		span.tp-cap.pick { position: relative; flex: 1 1 0; }
		/* The control itself is not seen, so its frame shows the focus; as an outline too, for forced colours and the classic controls. */
		span.tp-cap.pick:has(select:focus-visible), span.tp-cap.pick:has(:global(.still .box:focus-visible)) { box-shadow: var(--focus-ring); outline: 2px solid var(--pick-line, transparent); outline-offset: 1px; }
		:global(:root[data-controls='classic'][data-input='keyboard'] .tp-bar:has(> .pick)) { --pick-line: var(--text); }
		span.tp-cap.pick > select { position: absolute; inset: 0; width: 100%; height: 100%; opacity: 0; }
		.name { position: absolute; inset-inline: 8px 4px; display: flex; align-items: center; font: 600 min(13px, 3.45vw)/1.3 var(--font-ui); pointer-events: none; }
		.name > span { flex: 1; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
		span.tp-cap.go { position: relative; flex: none; }
		span.tp-cap.go > :global(.ui-btn) { width: var(--topbar-in); padding: 0; }
		span.tp-cap.go > :global(.ui-btn::after) { content: ''; position: absolute; inset: 0; }
		span.tp-cap.go > :global(.ui-btn > span:not(.spin)) { position: absolute; width: 1px; height: 1px; overflow: hidden; clip-path: inset(50%); white-space: nowrap; }
	}
	/* The title link is the 44px tap target on touch phones. */
	@media (pointer: coarse) { .missing .tp-who > a { display: inline-block; padding-block: 13px; } }
</style>
