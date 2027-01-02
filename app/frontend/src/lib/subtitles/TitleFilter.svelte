<script lang="ts">
	// Missing subtitles' title filter: a search box over every movie and show
	// with a missing subtitle. The list is read the first time the box is used
	// and only the first matches are drawn, so the page never holds it all.
	import { tick, untrack } from 'svelte';
	import { t } from '#lib/core/i18n/i18n.svelte.ts';
	import { popIn, popOut } from '#lib/core/transitions.ts';
	import { placePanel } from '#lib/ui/popover-place.ts';
	import Icon from '#lib/ui/Icon.svelte';
	import type { MissingTitles } from './missing-titles.svelte.ts';
	import { followOption, hasSearch, matchTitles, ofKind, optionTitle, titleIndex, titlesFor, TITLE_MATCHES, type MissingTitle } from './api.ts';

	let {
		store,
		value,
		name,
		kind = '',
		language = '',
		short = '',
		onchoose
	}: {
		/** The titles to choose from; read the first time the box is used. */
		store: MissingTitles;
		/** The chosen title's id; 0 for all of them. */
		value: number;
		/** The chosen title's name from the rows: undefined until they are read, '' when they do not name it. */
		name?: string;
		/** The kind picked beside the box: 'movie', 'episode', or '' for both. */
		kind?: string;
		/** The language picked beside the box; '' for every one. */
		language?: string;
		/** What a phone shows in the narrow box while no title is chosen. */
		short?: string;
		onchoose: (id: number) => void;
	} = $props();

	const uid = $props.id();
	const listId = `${uid}-list`;
	const statusId = `${uid}-status`;

	const titles = $derived(store.list);
	const loaded = $derived(store.loaded);
	const failed = $derived(!!store.failed);
	// The last name the rows gave the chosen title, kept when a filter change leaves its rows out.
	let named = $state({ id: 0, name: '' });
	$effect.pre(() => {
		if (value && name) named = { id: value, name };
	});
	// Only the options keep to the picked kind and language; a chosen title outside them is still named from the whole list.
	const index = $derived(titleIndex(titlesFor(titles, kind, language)));
	// Named as its option is, year included when the list has one, so same-named titles stay apart.
	const label = (m: MissingTitle) => (m.year ? `${m.name} (${m.year})` : m.name);
	const listed = $derived(value ? titles.find((x) => x.id === value) : undefined);
	const chosen = $derived(value ? (listed ? label(listed) : name || (named.id === value ? named.name : '')) : '');
	// A chosen title the rows do not name (none of its rows match the other
	// filters) and that the box has not named yet is looked up in the list.
	$effect(() => {
		if (value && name === '' && !chosen && !loaded && !failed) void store.read();
	});
	/** Whether the chosen title is known to be of another kind than the one picked. */
	export function otherKind(picked: string) {
		return !!listed && !ofKind([listed], picked).length;
	}
	let text = $state('');
	let editing = $state(false);
	let open = $state(false);
	// The option the arrow keys are on: 0 is All of them, then the matches.
	let active = $state(-1);
	let input = $state<HTMLInputElement>();
	let panel = $state<HTMLElement>();
	let pos = $state('');
	const PANEL_WIDTH = 440;

	const found = $derived(matchTitles(index, editing ? text : ''));
	const count = $derived(found.shown.length + 1);
	// Typing something to search for with no option on: Enter picks the first match, shown with a soft fill.
	const typed = $derived(open && editing && active < 0 && hasSearch(text) && found.shown.length > 0 ? 1 : -1);
	// The option Enter picks: the arrow keys' one, else the typed one.
	const current = $derived(active >= 0 ? active : typed);
	// A refresh can change the list under the arrow keys; the place follows its title.
	let shownBefore: { id: number }[] = [];
	$effect(() => {
		const shown = found.shown;
		untrack(() => (active = followOption(active, shownBefore, shown)));
		shownBefore = shown;
	});
	const said = $derived(
		failed
			? t('ui.loadError.couldNotLoad')
			: !loaded
				? t('ui.pageLoader.loading')
				: !found.shown.length && text.trim()
					? t('downloads.empty.noMatches', { q: text.trim() })
					: found.more
						? t('library.missingSubs.typeMore', { n: TITLE_MATCHES })
						: t(found.shown.length === 1 ? 'discover.search.resultCount.one' : 'discover.search.resultCount.other', { n: found.shown.length })
	);

	// A chosen title not named yet reads as loading, and as blank once the list does not have it either.
	const placeholder = $derived(
		!value ? t('library.missingSubs.all') : failed ? t('ui.loadError.couldNotLoad') : editing || chosen ? t('library.missingSubs.all') : name === undefined || !loaded ? t('ui.pageLoader.loading') : ''
	);

	function show() {
		// Typing over the chosen title's name replaces it. Selected again after the click, which drops the selection of a name that was already selected.
		if (value && !editing && !open) {
			input?.select();
			setTimeout(() => !editing && input?.select());
		}
		open = true;
		if (!loaded) void store.read();
	}
	// After a pick the box keeps focus with the new name selected, so typing starts a new search.
	$effect(() => {
		void chosen;
		if (!editing && input && document.activeElement === input) input.select();
	});
	function close() {
		open = false;
		active = -1;
		editing = false;
	}
	function choose(id: number) {
		close();
		text = '';
		// Focus stays in the box, as with a drop-down; a touch screen drops it to close its keyboard.
		if (window.matchMedia('(pointer: coarse)').matches) input?.blur();
		if (id !== value) onchoose(id);
	}
	function key(e: KeyboardEvent) {
		if (e.isComposing) return;
		if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
			e.preventDefault();
			const down = e.key === 'ArrowDown';
			if (!open) {
				show();
				active = down ? 0 : count - 1;
			} else active = active < 0 ? (down ? Math.max(typed, 0) : count - 1) : (active + (down ? 1 : -1) + count) % count;
		} else if (e.key === 'Enter') {
			// Emptied box and Enter: back to all of them.
			if (editing && !text.trim() && active < 0) {
				e.preventDefault();
				choose(0);
				return;
			}
			const id = open ? optionTitle(current, found.shown) : undefined;
			if (id === undefined) return;
			e.preventDefault();
			choose(id);
		} else if (e.key === 'Escape' && open) {
			e.preventDefault();
			e.stopPropagation();
			close();
		}
	}

	// The bar's blur makes a box for fixed children, so the list goes on the page's body, like Popover's panel.
	function toBody(node: HTMLElement) {
		document.body.appendChild(node);
		return { destroy: () => node.remove() };
	}
	function place() {
		if (!input || !panel) return;
		const b = input.getBoundingClientRect();
		const vh = window.innerHeight;
		const vw = document.documentElement.clientWidth;
		// As wide as the box at least, room for a long name, never past the window's edges.
		const width = Math.min(Math.max(b.width, PANEL_WIDTH), vw - 24);
		const rtl = getComputedStyle(input).direction === 'rtl';
		// Lined up with the box's start edge, or with its end edge when that keeps the panel on screen.
		const fits = rtl ? b.right - width >= 8 : b.left + width <= vw - 8;
		const p = placePanel(b, width, panel.offsetHeight, { width: vw, height: vh }, { rtl, align: fits ? 'start' : 'end' });
		const cap = p.maxHeight === undefined ? '' : ` max-height: ${p.maxHeight}px;`;
		pos = `width: ${width}px; left: ${p.left}px; ` + (p.up ? `bottom: ${vh - b.top + 6}px;` : `top: ${b.bottom + 6}px;`) + cap;
	}
	$effect(() => {
		if (!open || !panel) return;
		void found.shown.length;
		place();
		window.addEventListener('scroll', place, true);
		window.addEventListener('resize', place);
		// The box can move without a scroll or a resize, when the bar or the page around it reflows.
		const moved = new ResizeObserver(place);
		for (const el of [input, input?.closest('.tp-cap')?.parentElement, document.body]) if (el) moved.observe(el);
		return () => {
			window.removeEventListener('scroll', place, true);
			window.removeEventListener('resize', place);
			moved.disconnect();
		};
	});
	$effect(() => {
		if (active < 0 || !panel) return;
		void tick().then(() => panel?.querySelector(`#${CSS.escape(`${listId}-${active}`)}`)?.scrollIntoView({ block: 'nearest' }));
	});
</script>

<span class="tf" class:still={short && !editing}>
	{#if short && !editing}<span class="short" aria-hidden="true">{chosen || (value ? placeholder : short)}</span>{/if}
	<input
		bind:this={input}
		class="box"
		type="text"
		role="combobox"
		aria-label={short ? `${short}: ${t('library.missingSubs.movieOrShow')}` : t('library.missingSubs.movieOrShow')}
		aria-expanded={open}
		aria-controls={open ? listId : undefined}
		aria-autocomplete="list"
		aria-activedescendant={open && current >= 0 ? `${listId}-${current}` : undefined}
		aria-describedby={statusId}
		value={editing ? text : chosen}
		{placeholder}
		autocomplete="off"
		spellcheck="false"
		onclick={show}
		oninput={(e) => {
			text = e.currentTarget.value;
			editing = true;
			active = -1;
			show();
		}}
		onkeydown={key}
		onblur={close}
		data-testid="title-filter"
	/>
	{#if value || (editing && text)}
		<button type="button" class="end clear" aria-label={t('discover.search.clear')} onpointerdown={(e) => e.preventDefault()} onclick={() => choose(0)} data-testid="title-filter-clear"><Icon name="x" size={14} /></button>
	{:else}
		<span class="end chev" aria-hidden="true"><Icon name="chevronDown" size={16} stroke={3} /></span>
	{/if}
</span>
<!-- Read out only: a note here would change the bar's size. -->
<span class="sr-only" id={statusId} role="status">{failed || open ? said : ''}</span>
{#if open}
	<!-- A press anywhere on the list keeps focus in the box, so blur does not close it first. -->
	<!-- svelte-ignore a11y_no_static_element_interactions -->
	<div bind:this={panel} class="panel" style={pos} use:toBody in:popIn out:popOut onpointerdown={(e) => e.preventDefault()}>
		<div id={listId} role="listbox" aria-label={t('library.missingSubs.movieOrShow')}>
			<div id="{listId}-0" class="opt" class:on={active === 0} role="option" aria-selected={value === 0} tabindex="-1" onclick={() => choose(0)} onkeydown={(e) => e.key === 'Enter' && choose(0)}>{t('library.missingSubs.all')}</div>
			{#each found.shown as m, i (m.id)}
				<div id="{listId}-{i + 1}" class="opt" class:on={active === i + 1} class:soft={typed === i + 1} role="option" aria-selected={value === m.id} tabindex="-1" onclick={() => choose(m.id)} onkeydown={(e) => e.key === 'Enter' && choose(m.id)}>
					<span class="nm" title={label(m)}>{label(m)}</span>
					<span class="n">{t('library.missingSubs.count', { n: m.count })}</span>
				</div>
			{/each}
		</div>
		<!-- The status region beside the box reads these out. -->
		<div aria-hidden="true">
			{#if failed}<p class="note">{t('ui.loadError.couldNotLoad')}</p>
			{:else if !loaded}<p class="note">{t('ui.pageLoader.loading')}</p>{/if}
			{#if loaded && !found.shown.length && text.trim()}<p class="note">{t('downloads.empty.noMatches', { q: text.trim() })}</p>{/if}
		</div>
		<!-- Kept in view at the panel's foot, not only after the last match. -->
		{#if found.more}<p class="note more" aria-hidden="true">{t('library.missingSubs.typeMore', { n: TITLE_MATCHES })}</p>{/if}
	</div>
{/if}

<style>
	/* Looks like the drop-downs beside it in the bar. */
	.tf { position: relative; display: inline-flex; align-items: center; min-width: 0; }
	.box {
		width: 220px; min-width: 0; height: var(--topbar-in); min-height: var(--topbar-in); padding-block: 0; padding-inline: 14px 30px;
		border: 0; border-radius: var(--r-btn); background: transparent; box-shadow: none; color: var(--text);
		font: 600 13.5px/1 var(--font-ui); text-overflow: ellipsis;
	}
	.box::placeholder { color: var(--text); }
	.box:hover { background-color: color-mix(in srgb, var(--text) 7%, transparent); }
	/* The app tints a clicked text field; this one stays like the drop-downs. */
	.tf .box:focus { background-color: transparent !important; }
	.tf .box:focus-visible { outline: none; box-shadow: var(--focus-ring) !important; }
	.end { position: absolute; inset-inline-end: 8px; display: grid; place-items: center; color: var(--text-muted); }
	/* Drawn like the drop-downs' own arrow: its size, weight, place and the text colour. */
	.chev { inset-inline-end: 0; color: var(--text); pointer-events: none; }
	.clear { width: 28px; height: 28px; inset-inline-end: 2px; border-radius: 50%; cursor: pointer; }
	.clear:hover { background: color-mix(in srgb, var(--text) 10%, transparent); color: var(--text); }
	/* The same panel as Popover and Menu. */
	.panel {
		position: fixed; z-index: 70; max-width: calc(100vw - 24px); max-height: min(50dvh, 360px); overflow: auto; overscroll-behavior: contain;
		padding: 6px; border-radius: calc(14px * var(--radius-scale, 1)); --panel-bg: var(--surface-1); background: var(--panel-bg); color: var(--text);
		box-shadow: var(--shadow-lift), 0 0 0 1px light-dark(var(--line), transparent);
	}
	:global(html[data-tint]) .panel { --panel-bg: color-mix(in srgb, var(--tint-bg, #1d1d22) 86%, #fff); color: #fff; }
	.opt { display: flex; align-items: center; gap: 10px; min-height: 36px; padding-inline: 10px; border-radius: calc(8px * var(--radius-scale, 1)); font: var(--t-callout); font-size: 15px; cursor: pointer; }
	/* Two lines at most; the full name is in the title. */
	.nm { flex: 1; min-width: 0; display: -webkit-box; -webkit-box-orient: vertical; -webkit-line-clamp: 2; line-clamp: 2; overflow: hidden; overflow-wrap: anywhere; }
	.n { flex: none; color: var(--text-muted); font: var(--t-footnote); }
	.opt:hover, .opt.soft { background: var(--surface-3); }
	.opt.on { background: var(--surface-3); box-shadow: inset 0 0 0 2px color-mix(in srgb, var(--text) 35%, transparent); }
	.note { margin: 0; padding: 8px 10px 4px; color: var(--text-muted); font: var(--t-footnote); }
	.more { position: sticky; bottom: -6px; padding-bottom: 8px; background: var(--panel-bg); }
	@media (pointer: coarse) { .opt { min-height: 44px; } }
	.short { display: none; }
	@media (max-width: 639px) {
		.tf, .box { width: 100%; }
		/* The box needs 16px on a phone, too wide for a place in a row: until something is typed it shows smaller text. */
		.still .box { opacity: 0; }
		.short { position: absolute; inset-inline: 5px 20px; display: block; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; font: 600 min(13px, 3.45vw)/1.3 var(--font-ui); pointer-events: none; }
		.short:has(~ .clear) { inset-inline-end: 28px; }
	}
</style>
