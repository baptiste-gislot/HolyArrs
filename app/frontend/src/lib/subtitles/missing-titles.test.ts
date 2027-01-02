import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { api } from '#lib/core/api.ts';
import { MissingTitles } from './missing-titles.svelte.ts';

const dune = { id: 1, name: 'Dune', kind: 'movie', count: 1 };

describe('the list of titles with a missing subtitle', () => {
	beforeEach(() => vi.useFakeTimers());
	afterEach(() => {
		vi.useRealTimers();
		vi.restoreAllMocks();
	});
	it('is read again at most once in 30 seconds, however much news comes, and not before anything asked for it', async () => {
		const at: number[] = [];
		const get = vi.spyOn(api, 'get').mockImplementation(async () => {
			at.push(Date.now());
			return { titles: [dune] };
		});
		const store = new MissingTitles();
		store.soon();
		await vi.advanceTimersByTimeAsync(60_000);
		expect(get).not.toHaveBeenCalled();
		await store.read();
		expect(store.list).toEqual([dune]);
		// News every second for two minutes.
		for (let s = 0; s < 120; s++) {
			await vi.advanceTimersByTimeAsync(1_000);
			store.soon();
		}
		expect(at.length).toBeGreaterThanOrEqual(4);
		for (const [i, t] of at.slice(1).entries()) expect(t - at[i]).toBeGreaterThanOrEqual(30_000);
		// After a quiet while the next news is read at once.
		await vi.advanceTimersByTimeAsync(60_000);
		const before = get.mock.calls.length;
		store.soon();
		expect(get).toHaveBeenCalledTimes(before + 1);
		store.stop();
		await vi.advanceTimersByTimeAsync(60_000);
		expect(get).toHaveBeenCalledTimes(before + 1);
	});
	it('keeps what it had when a refresh fails, and says why when the first read does', async () => {
		const get = vi.spyOn(api, 'get').mockRejectedValueOnce(new Error('down'));
		const store = new MissingTitles();
		await store.read();
		expect([store.loaded, store.failed]).toEqual([false, 'down']);
		get.mockResolvedValueOnce({ titles: [dune] });
		await store.read();
		expect([store.loaded, store.failed]).toEqual([true, '']);
		get.mockRejectedValueOnce(new Error('down'));
		await store.read();
		expect([store.list, store.failed]).toEqual([[dune], '']);
	});
});
