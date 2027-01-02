import { expect, test } from '@playwright/test';
import { owner, signIn } from '../helpers/helpers.ts';

// The same data seeded on two trackers shows as one row. A decision either of
// the two waits for shows on that row and in its details (#3584).

const reason = 'The archive files look damaged or incomplete, so they could not be unpacked.';
const row = (id: number, tracker: string) => ({
	id, phase: 'done', state: 'seeding', label: 'Seeding', text: '', progress: 1, speed: 0, active: false, name: 'Iron.Lullaby.2024.1080p.WEB-DL-QUILL',
	title: 'Iron Lullaby', title_id: 2, version: 'Main', downloader: 'qBittorrent', downloader_id: 1, protocol: 'torrent', group: 'same-data', tracker, hash: `h${id}`,
	size: 4_000_000_000, updated_at: '2026-01-02T00:00:00Z', started_at: `2026-01-0${id}T00:00:00Z`, can_act: true
});

for (const waiting of [1, 2]) {
	test(`a decision of tracker ${waiting} of a joined row shows on the row and in its details`, async ({ page }) => {
		await page.setViewportSize({ width: 1440, height: 900 });
		await signIn(page, owner());
		await page.route(/\/api\/v1\/downloads\/view\?/, (r) => r.fulfill({ json: { downloads: [row(1, 'one.example'), row(2, 'two.example')] } }));
		await page.route(/\/api\/v1\/needs-decision/, (r) =>
			r.fulfill({ json: { count: 1, items: [{ slot_id: 9, title_id: 2, title: 'Iron Lullaby', kind: 'movie', version: 'Main', versions: 1, why: 'conflict', reason, has_copy: false, since: '2026-01-02T00:00:00Z', download_id: waiting }] } })
		);
		await page.goto('/downloads');
		const line = page.getByTestId('dl-line');
		await expect(line).toHaveCount(1);
		await expect(line).toContainText('Iron Lullaby');
		await expect(line).toContainText('Review');
		await line.click();
		await expect(page.getByTestId('dl-pane')).toContainText('could not be unpacked');
	});
}

test('a joined row shows that its second torrent waits for free space, and a link to that torrent opens the row', async ({ page }) => {
	await page.setViewportSize({ width: 1440, height: 900 });
	await signIn(page, owner());
	const wait = { download_id: 2, title_id: 2, name: 'Iron Lullaby', path: '/media/movies', need: 4_000_000_000, free: 1_000_000_000 };
	await page.route(/\/api\/v1\/downloads\/view\?/, (r) => r.fulfill({ json: { downloads: [row(1, 'one.example'), row(2, 'two.example')], space_waits: [wait] } }));
	await page.goto('/downloads?open=2');
	await expect(page.getByTestId('dl-line')).toHaveCount(1);
	await expect(page.getByTestId('dl-pane')).toContainText('Iron Lullaby');
	await expect(page.getByTestId('space-wait').first()).toBeVisible();
});

// HolyArrs sent both: the row is built from the one still downloading, and Home's link is to the other's decision.
test('a joined row built from a running torrent still asks for the other one\u2019s decision', async ({ page }) => {
	await page.setViewportSize({ width: 1440, height: 900 });
	await signIn(page, owner());
	const rows = [{ ...row(1, 'one.example'), phase: 'downloading', state: 'downloading', active: true, progress: 0.5, speed: 2_000_000 }, { ...row(2, 'two.example'), phase: 'needs_a_decision' }];
	await page.route(/\/api\/v1\/downloads\/view\?/, (r) => r.fulfill({ json: { downloads: rows } }));
	await page.route(/\/api\/v1\/needs-decision/, (r) =>
		r.fulfill({ json: { count: 1, items: [{ slot_id: 9, title_id: 2, title: 'Iron Lullaby', kind: 'movie', version: 'Main', versions: 1, why: 'conflict', reason, has_copy: false, since: '2026-01-02T00:00:00Z', download_id: 2 }] } })
	);
	await page.goto('/downloads?show=problems.decide&slot=9');
	const line = page.getByTestId('dl-line');
	await expect(line).toHaveCount(1);
	await expect(line).toContainText('Review');
	await expect(page.getByTestId('dl-pane')).toContainText('could not be unpacked');
	// The running torrent still counts in the page's speed.
	await expect(page.getByTestId('dl-speed').first()).toContainText('2 MB/s');
});

// A member may watch but is never sent the decisions.
test('a joined row reads Review without the decision list', async ({ page }) => {
	await signIn(page, owner());
	await page.route(/\/api\/v1\/downloads\/view\?/, (r) => r.fulfill({ json: { downloads: [row(1, 'one.example'), { ...row(2, 'two.example'), phase: 'needs_a_decision' }] } }));
	await page.route(/\/api\/v1\/needs-decision/, (r) => r.fulfill({ json: { count: 0, items: [] } }));
	await page.goto('/downloads');
	await expect(page.getByTestId('dl-line')).toHaveCount(1);
	await expect(page.getByTestId('dl-line')).toContainText('Review');
});
