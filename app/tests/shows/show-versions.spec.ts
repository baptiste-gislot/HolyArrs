import { devices, expect, test, type Browser, type Page, type Locator } from '@playwright/test';
import { noSidewaysScroll, owner, signIn, openSeasonNamed, addFromSearch, openLibraryTab, openOwnTab, inLibrary } from '../helpers/helpers.ts';
import { axe } from '../helpers/axe.ts';
import { qbitPort } from '../fakes/ports.mjs';

// Several Versions per show (4.8.11): Tidal Atlas is added with a second
// 4K Version from the add dialog; the show page lists both Versions and
// every episode's state per Version; Search now on the season takes the
// 1080p pack for the main Version and the 2160p pack for 4K; History names
// the Version; a Version is changed, a third added and removed, and a
// Version with a download under way is not removed; a phone.
test.describe.configure({ mode: 'serial' });

let page: Page;

async function fresh(browser: Browser) {
	return (await browser.newContext()).newPage();
}

// Tidal Atlas on its Library tab (seasons, Versions and History live there).
async function openShow(p: Page) {
	await p.goto('/library?kind=show');
	await (await inLibrary(p, 'Tidal Atlas')).click();
	await expect(p.getByRole('heading', { level: 1 })).toContainText('Tidal Atlas');
	await openLibraryTab(p);
}

/** openRow opens one Version's row, if it is not open yet. */
async function openRow(card: Locator, i: number) {
	const row = card.getByTestId('version').nth(i);
	if ((await row.getAttribute('open')) === null) await row.locator('summary').click();
}

async function openSeason(p: Page) {
	const s = await openSeasonNamed(p, 'Season 1');
	await expect(s.getByRole('button', { name: /^Episode \d+:/ }).first()).toBeVisible();
	return s;
}

test.beforeAll(async ({ browser }) => {
	page = await fresh(browser);
	await signIn(page, owner());
});

test('add Tidal Atlas with a second 4K Version', async () => {
	const dialog = await addFromSearch(page, 'tidal atlas', 'Tidal Atlas', 'show');
	await dialog.getByLabel('Seasons to keep up to date').selectOption('all');
	await dialog.getByLabel('Also keep a second Version').check();
	await expect(dialog.getByLabel('Version name')).toHaveValue('4K');
	await expect(dialog.getByLabel('Pick rules for this Version').locator('option:checked')).toHaveText('4K');
	await expect(dialog.getByText('the show gets its own folder named with')).toBeVisible();
	await axe(page, 'add a show with a second Version');
	await dialog.getByRole('button', { name: 'Add to Library' }).click();
	await expect(dialog).toBeHidden();

	await openShow(page);
	const versions = page.getByTestId('show-versions').getByTestId('version');
	await expect(versions).toHaveCount(2);
	await expect(versions.nth(0)).toContainText('the main Version');
	await expect(versions.nth(1).locator('summary .chip-rules')).toHaveText('4K');
	const s1 = await openSeason(page);
	await expect(s1.locator('[data-testid="status-label"]').first()).toHaveText('Missing');
});

test('Search now on the season fills each Version with its own pack; History names the Version', async () => {
	test.setTimeout(120_000); // a search, two downloads and History
	await openShow(page);
	// The 4K Version downloads into its own category; the main one keeps the Downloader's.
	const card = page.getByTestId('show-versions');
	await openRow(card, 1);
	await card.getByRole('button', { name: 'Change the 4K Version' }).click();
	const vd = page.getByRole('dialog').filter({ hasText: 'Change the 4K Version' });
	await vd.getByLabel('Category', { exact: true }).fill('  tv-4k  ');
	await vd.getByRole('button', { name: 'Save' }).click();
	await expect(vd).toBeHidden();
	await card.getByRole('button', { name: 'Change the 4K Version' }).click();
	await expect(vd.getByLabel('Category', { exact: true })).toHaveValue('tv-4k');
	await vd.getByRole('button', { name: 'Cancel' }).click();
	const s1 = await openSeason(page);
	await s1.getByRole('button', { name: 'Get the missing episodes of season 1' }).click();
	await expect(page.getByRole('status')).toContainText('Searching for Tidal Atlas Season 1');
	// The season rows are read when opened: reload until the first episode is no longer missing.
	await expect(async () => {
		await page.reload();
		const s = await openSeason(page);
		await expect(s.locator('[data-testid="status-label"]').first()).not.toHaveText('Missing', { timeout: 1000 });
	}).toPass({ timeout: 30_000 });
	const cats = async () => ((await (await fetch(`http://127.0.0.1:${qbitPort}/api/v2/torrents/info`)).json()) as { name: string; category: string }[]).map((t) => t.category);
	await expect.poll(cats, { timeout: 30_000 }).toContain('tv-4k');
	expect((await cats()).filter((c) => c !== 'tv-4k').length).toBeGreaterThan(0);
	// The History tab shows what happened.
	await openOwnTab(page, 'History');
	await expect(page.getByTestId('title-history').getByTestId('history-row').first()).toBeVisible({ timeout: 20_000 });
	await page.goto('/downloads/history');
	// The list names the title only; the opened row names the Version (the main one adds nothing).
	const downloads = page.locator('[data-testid="history-row"][data-steps]').filter({ hasText: 'Tidal Atlas' });
	await expect(async () => {
		await page.reload();
		await expect(downloads).toHaveCount(2, { timeout: 2000 });
	}).toPass({ timeout: 60_000 });
	const pane = page.getByTestId('history-inplace');
	let named = 0;
	// An opened row turns into its details, so the other one is then the only closed row.
	for (let i = 0; i < 2; i++) {
		await downloads.first().click();
		await expect(downloads).toHaveCount(1);
		await expect(pane.getByTestId('history-steps')).toBeVisible();
		if (/·\s*4K/.test(await pane.innerText())) named++;
	}
	expect(named, 'one of the two downloads is the 4K Version').toBe(1);
	await expect(pane.getByTestId('history-steps').locator('li')).toHaveCount(3);
	await expect(pane.getByTestId('history-steps').locator('[data-state="done"]').first()).toBeVisible();
});

test('change, add and remove Versions; a busy Version stays', async () => {
	await openShow(page);
	const card = page.getByTestId('show-versions');
	// Each Version is a closed row until it is opened.
	await expect(card.getByRole('button', { name: 'Change the 4K Version' })).toBeHidden();
	await openRow(card, 1);
	await card.getByRole('button', { name: 'Change the 4K Version' }).click();
	const vd = page.getByRole('dialog').filter({ hasText: 'Change the 4K Version' });
	await vd.getByLabel('Keep up to date').uncheck();
	await vd.getByRole('button', { name: 'Save' }).click();
	await expect(vd).toBeHidden();
	await expect(card.getByTestId('version').nth(1)).toContainText(/not kept up to date/i);

	await card.getByRole('button', { name: 'Add', exact: true }).click();
	const ad = page.getByRole('dialog').filter({ hasText: 'Add a Version of Tidal Atlas' });
	await ad.getByLabel('Version name').fill('Small');
	await ad.getByRole('button', { name: 'Add copy' }).click();
	await expect(card.getByTestId('version')).toHaveCount(3);
	await openRow(card, 2);
	await card.getByRole('button', { name: 'Version actions for Small' }).click();
	await page.getByRole('menuitem', { name: 'Remove Small' }).click();
	await expect(page.getByText('Remove the Small Version of this show? Files on disk are not touched.')).toBeVisible();
	await page.getByTestId('ask-yes').click();
	await expect(card.getByTestId('version')).toHaveCount(2);
	await expect(card.getByRole('button', { name: 'Remove Main' })).toHaveCount(0);
	// Main keeps its menu (relink) and offers Remove only while it holds no file and another Version can take over (#3210).
	// Here both packs are still downloading: Main holds no file and the 4K Version can take over, so Remove is offered.
	expect(await page.evaluate(async () => {
		const id = location.pathname.split('/')[2];
		const { versions } = await (await fetch(`/api/v1/titles/${id}`)).json();
		const main = versions.find((v: { main: boolean }) => v.main).id;
		const { episodes } = await (await fetch(`/api/v1/titles/${id}/episodes`)).json();
		return episodes.some((e: { slots: { version_id: number; file_id?: number }[] }) => e.slots.some((x) => x.version_id === main && !!x.file_id));
	}), 'Main holds no file yet').toBe(false);
	await openRow(card, 0);
	await card.getByRole('button', { name: /^Version actions for Main/ }).click();
	await expect(page.getByRole('menuitem', { name: /^Remove/ })).toHaveCount(1);
	await page.keyboard.press('Escape');

	// The 4K pack is downloading or placed: the Version is not removed.
	await openRow(card, 1);
	await card.getByRole('button', { name: 'Version actions for 4K' }).click();
	await page.getByRole('menuitem', { name: 'Remove 4K' }).click();
	await page.getByTestId('ask-yes').click();
	await expect(page.getByText(/download or import under way|still has files/)).toBeVisible();
	await expect(card.getByTestId('version')).toHaveCount(2);
	await axe(page, 'show page with two Versions');
});

test('the Versions card on a phone', async ({ browser }) => {
	const ctx = await browser.newContext({ ...devices['Pixel 7'] });
	const phone = await ctx.newPage();
	await signIn(phone, owner());
	await openShow(phone);
	await expect(phone.getByTestId('show-versions').getByTestId('version')).toHaveCount(2);
	// The episode rows and sheet show one Version at a time, the main one first (#1973).
	const sw = phone.getByTestId('version-switch');
	await expect(sw.getByRole('radio', { name: 'Main' })).toBeChecked();
	await sw.getByRole('radio', { name: '4K' }).click();
	await expect(sw.getByRole('radio', { name: '4K' })).toBeChecked();
	// Arrow keys move the pick and the focus, as in any radio group.
	await phone.keyboard.press('ArrowLeft');
	await expect(sw.getByRole('radio', { name: 'Main' })).toBeChecked();
	await expect(sw.getByRole('radio', { name: 'Main' })).toBeFocused();
	await phone.keyboard.press('ArrowLeft');
	await expect(sw.getByRole('radio', { name: '4K' })).toBeChecked();
	await noSidewaysScroll(phone);
	await axe(phone, 'show Versions on a phone');
	await ctx.close();
});
