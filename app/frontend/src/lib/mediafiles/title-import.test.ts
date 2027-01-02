import { afterEach, describe, expect, it, vi } from 'vitest';
import { session } from '../core/session.svelte.ts';
import { pickLine, startPick, type ByHandFile } from './import-files.ts';
import { importScope, titleImportItems, titleImportPath } from './title-import.ts';

afterEach(() => vi.restoreAllMocks());

const file = (name: string, over: Partial<ByHandFile['guess']> = {}, size = 10): ByHandFile => ({
	path: `/in/${name}`,
	name,
	size,
	kind: 'video',
	guess: { title_id: 7, title_name: 'Copper Valley', title_kind: 'show', version_id: 3, season: 1, episode: 2, confidence: 1, ...over }
});

describe('import files by hand from one title', () => {
	it('carries the title, season and episode in the address and back', () => {
		for (const [scope, path] of [
			[{ title_id: 7 }, '/library/import-files?title=7'],
			[{ title_id: 7, version_id: 4, season: 1 }, '/library/import-files?title=7&version=4&season=1'],
			[{ title_id: 7, season: 0 }, '/library/import-files?title=7&season=0'],
			[{ title_id: 7, season: 2, episode: 5 }, '/library/import-files?title=7&season=2&episode=5']
		] as const) {
			expect(titleImportPath(scope)).toBe(path);
			expect(importScope(new URL(path, 'http://x').searchParams)).toEqual(scope);
		}
	});

	it('reads no title from an address without one', () => {
		for (const q of ['', 'path=/in', 'title=', 'title=abc', 'title=0', 'season=1']) expect(importScope(new URLSearchParams(q))).toBeNull();
		expect(importScope(new URLSearchParams('title=7&episode=3'))).toEqual({ title_id: 7 });
	});

	it('offers the entry only to people who may open the page', () => {
		const can = vi.spyOn(session, 'can').mockReturnValue(false);
		expect(titleImportItems(7)).toEqual([]);
		can.mockImplementation((p) => p === 'settings');
		expect(titleImportItems(7, 1)).toEqual([{ label: 'Import files by hand', icon: 'folderMove', href: expect.stringMatching(/\/library\/import-files\?title=7&season=1$/) }]);
	});

	it('names the Version of a pick when it is known', () => {
		expect(pickLine({ ...startPick(file('a.mkv'))!, version_name: '4K' })).toBe('Copper Valley · S01E02 · 4K');
	});
});
