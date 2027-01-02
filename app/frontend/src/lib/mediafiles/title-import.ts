// Import files by hand started from one title: its address and its menu entry.
import type { MenuItem } from '../ui/Menu.svelte';
import { to } from '../core/paths.ts';
import { session } from '../core/session.svelte.ts';
import { t } from '../core/i18n/i18n.svelte.ts';

/** The movie or show, or the season or episode of it, an import was started from. */
export interface ImportScope {
	title_id: number;
	/** One of its Versions; none is the main one. */
	version_id?: number;
	season?: number;
	episode?: number;
}

export function titleImportPath(scope: ImportScope): string {
	const q = new URLSearchParams({ title: String(scope.title_id) });
	if (scope.version_id) q.set('version', String(scope.version_id));
	if (scope.season !== undefined) q.set('season', String(scope.season));
	if (scope.season !== undefined && scope.episode !== undefined) q.set('episode', String(scope.episode));
	return `/library/import-files?${q}`;
}

export function importScope(params: { get(name: string): string | null }): ImportScope | null {
	const read = (name: string) => (/^\d+$/.test(params.get(name) ?? '') ? Number(params.get(name)) : undefined);
	const title_id = read('title');
	if (!title_id) return null;
	const version_id = read('version');
	const season = read('season');
	const episode = season === undefined ? undefined : read('episode');
	return { title_id, ...(version_id ? { version_id } : {}), ...(season === undefined ? {} : { season }), ...(episode === undefined ? {} : { episode }) };
}

/** The menu entry, for the people who may open the page. */
export function titleImportItems(title_id: number, season?: number, episode?: number, version_id?: number): { label: string; icon: 'folderMove'; href: string }[] {
	if (!session.can('settings')) return [];
	return [{ label: t('library.byHand.title'), icon: 'folderMove', href: to(titleImportPath({ title_id, version_id, season, episode })) }] satisfies MenuItem[];
}
