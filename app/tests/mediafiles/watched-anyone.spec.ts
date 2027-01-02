import { expect, test } from '@playwright/test';
import { api } from '../helpers/api.ts';
import { owner, signIn } from '../helpers/helpers.ts';

// The owner's "Watched by anyone" filter keeps only the titles some account watched. The server filters the
// list, so the watched mark is a real one: watch history is on for this test and one movie is marked.
test('the owner filters the Library to titles anybody watched', async ({ page }) => {
	await signIn(page, owner());
	const call = await api(page);
	const { titles } = (await (await call('GET', '/titles')).json()) as { titles: { id: number; name: string; kind: string }[] };
	const seen = titles.find((t) => t.kind === 'movie')!;
	const before = (await (await call('GET', '/settings/watch-history')).json()) as { enabled: boolean };
	try {
		expect((await call('PUT', '/settings/watch-history', { enabled: true })).ok()).toBe(true);
		expect((await call('PUT', `/titles/${seen.id}/watched`, { watched: true })).ok()).toBe(true);
		await page.goto('/library?watched=anyone&layout=table');
		const chip = page.getByRole('button', { name: 'Watched by anyone', exact: true });
		await expect(chip).toBeVisible();
		const rows = page.locator('[data-testid="library-card"], [data-testid="library-row"]');
		await expect(rows).toHaveCount(1);
		await expect(rows).toContainText(seen.name);
		await chip.click();
		await expect(page).not.toHaveURL(/watched=anyone/);
	} finally {
		expect((await call('PUT', `/titles/${seen.id}/watched`, { watched: false })).ok()).toBe(true);
		expect((await call('PUT', '/settings/watch-history', before)).ok()).toBe(true);
	}
});
