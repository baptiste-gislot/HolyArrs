import { describe, expect, it } from 'vitest';
import { lang } from '../core/i18n/i18n.svelte.ts';
import en from '../core/i18n/messages/en/server-lines.json';
import { decisionsFor, inReview, reasonLine, reviewReason } from './decision-reason.ts';
import { groupRows } from './groups.ts';
import { stageOf } from './status-tabs.ts';
import { problem } from './problem.ts';
import type { Decision, DownloadRow } from '../core/types.ts';

const decision = (o: Partial<Decision> = {}) => ({ slot_id: 1, title_id: 2, title: 'Iron Lullaby', kind: 'movie', version: 'Main', versions: 1, why: 'ran_out', reason: '', has_copy: false, since: '', ...o }) as Decision;
const row = (o: Partial<DownloadRow> = {}) => ({ id: 7, phase: 'failed', state: 'failed', label: 'Failed', text: '', progress: 0, active: false, name: 'Iron.Lullaby', ...o }) as DownloadRow;

describe('the reason a Review row shows', () => {
	it('is the reason itself, never an import that did not happen', () => {
		const reason = 'The download failed and no other Release passed the Pick rules (3 found, 3 refused).';
		const r = inReview(row(), [decision({ reason })]);
		expect(r.phase).toBe('needs_a_decision');
		expect(problem(r)).toEqual({ text: 'import blocked', tone: 'fail', said: reason });
	});
	it('falls back on what kind of stop it is when no reason was saved', () => {
		expect(reviewReason([decision()])).toContain('ran out of Releases');
		expect(reviewReason([decision({ why: 'taken' })])).toContain('Another app took the files');
	});
	it('is said once for a pack whose episodes share it', () => {
		const reason = 'The archive files look damaged or incomplete, so they could not be unpacked.';
		expect(reviewReason([decision({ why: 'conflict', reason }), decision({ slot_id: 2, why: 'conflict', reason })])).toBe(reason);
	});
	const pack = Array.from({ length: 10 }, (_, i) => ({ slot_id: i + 1 })) as unknown as Decision['pack'];
	it('says how many wait when each file of a pack was stopped with its own line', () => {
		const ds = [1, 2].map((n) => decision({ slot_id: n, kind: 'show', why: 'conflict', pack, reason: `The file for S01E0${n} could not be placed: no room.` }));
		expect(problem(inReview(row(), ds))?.said).toBe('2 of the 10 episodes in this download need a decision');
	});
	it('says how many wait, as the details do, when a pack waits for different reasons', () => {
		const ran = decision({ kind: 'show', pack, reason: 'Searched again and no Release passed the Pick rules (0 found, 0 refused).' });
		const unsent = decision({ slot_id: 2, kind: 'show', pack, why: 'not_sent', reason: 'Not sent: no tags.' });
		const stuck = decision({ slot_id: 3, kind: 'show', pack, why: 'conflict', reason: 'Nothing could be placed.' });
		expect(reviewReason([ran, unsent])).toBe('2 of the 10 episodes in this download need a decision');
		expect(reviewReason([unsent, ran, stuck])).toBe('3 of the 10 episodes in this download need a decision');
		expect(reviewReason([ran, unsent].map((d) => ({ ...d, kind: 'artist' as const })))).toBe('2 of the 10 tracks in this download need a decision');
	});
	it('still names a reason when the pack is not known', () => {
		expect(reviewReason([decision({ reason: 'One.' }), decision({ slot_id: 2, reason: 'Two.' })])).toBe('One.');
	});
	it('is said on a Usenet row too, over what the Downloader last wrote', () => {
		const reason = 'The download failed and no other Release passed the Pick rules (3 found, 3 refused).';
		for (const [text, cause] of [['Aborted, missing articles', 'missing articles'], ['Repair failed', 'repair needed']]) {
			const r = inReview(row({ protocol: 'usenet', text }), [decision({ reason })]);
			expect(problem(r)).toEqual({ text: cause, tone: 'fail', said: reason });
		}
	});
	it('reaches a row the server already placed in Review', () => {
		expect(inReview(row({ phase: 'needs_a_decision' }), [decision()]).reviewWhy).toContain('ran out of Releases');
	});
	it('leaves a row alone with no decision or while it is moving', () => {
		const still = row();
		expect(inReview(still, undefined)).toBe(still);
		const moving = row({ phase: 'downloading', active: true });
		expect(inReview(moving, [decision()])).toBe(moving);
	});
});

it('a refused Release link is said in the picked language', () => {
	const refused = decision({ why: 'link_refused', reason: `Not sent: ${en['server.downloads.the-release-link-leads-to-a']}.` });
	expect(reasonLine(refused)).toMatch(/^The Release link leads to /);
	const start = { value: lang.value, words: lang.words };
	lang.value = 'de';
	lang.words = { 'server.downloads.the-release-link-leads-to-a': 'der Link führt zu einer gesperrten Adresse' };
	try {
		expect(reasonLine(refused)).toMatch(/^Der Link führt zu einer gesperrten Adresse/);
	} finally {
		lang.value = start.value;
		lang.words = start.words;
	}
});

describe('the decisions of a joined row', () => {
	const torrent = (id: number) => row({ id, phase: 'done', state: 'seeding', group: 'g', protocol: 'torrent', downloader_id: 1 });
	const [joined] = groupRows([torrent(1), torrent(2)]);
	it('are those of any of its torrents, not only the one it is built from', () => {
		for (const id of [1, 2]) {
			const ds = decisionsFor(joined, new Map([[id, [decision({ download_id: id })]]]));
			expect(ds.map((d) => d.download_id)).toEqual([id]);
			expect(inReview(joined, ds).phase).toBe('needs_a_decision');
		}
	});
	it('are all shown when more than one waits', () => {
		const by = new Map([[1, [decision({ slot_id: 1, download_id: 1 })]], [2, [decision({ slot_id: 2, download_id: 2 })]]]);
		expect(decisionsFor(joined, by).map((d) => d.slot_id)).toEqual([1, 2]);
	});
	it('are none when nothing waits, and a single row keeps its own', () => {
		expect(decisionsFor(joined, new Map())).toEqual([]);
		expect(decisionsFor(row({ id: 7 }), new Map([[7, [decision()]], [8, [decision()]]]))).toHaveLength(1);
	});
});

// HolyArrs sent both torrents: the row is built from one of them and the other waits.
describe('a joined row judged torrent by torrent', () => {
	const torrent = (id: number, o: Partial<DownloadRow> = {}) => row({ id, phase: 'done', state: 'seeding', group: 'g', protocol: 'torrent', downloader_id: 1, ...o });
	const view = (a: object, b: object, waiting = 2) => {
		const [joined] = groupRows([torrent(1, a), torrent(2, b)]);
		return inReview(joined, [decision({ download_id: waiting })]);
	};
	const running = { phase: 'downloading', state: 'downloading', active: true, progress: 0.5 };
	it.each([
		['paused', { phase: 'paused', state: 'paused', active: true }],
		['downloading', running],
		['waiting for files', { phase: 'waiting_to_import', text: 'Waiting for the files to arrive; HolyArrs will check again automatically.' }],
		['checking', { client_hint: 'checking' }]
	])('reads Review when the row is built from a torrent that is %s', (_, lead) => {
		const out = view(lead, { phase: 'needs_a_decision' });
		expect([stageOf(out), out.reviewWhy]).toEqual(['decide', reasonLine(decision())]);
	});
	it('reads Review for a member, who is never sent the decisions', () => {
		const [joined] = groupRows([torrent(1), torrent(2, { phase: 'needs_a_decision' })]);
		const out = inReview(joined, []);
		expect([stageOf(out), problem(out)]).toEqual(['decide', { text: 'import blocked', tone: 'fail' }]);
		expect(inReview(groupRows([torrent(1), torrent(2)])[0], []).phase).toBe('done');
	});
	it('says what it did before when the torrent with the decision is still running', () => {
		expect(view({}, running).phase).toBe('done');
	});
	it('counts the episodes of one torrent when both are season packs', () => {
		const pack = [1, 2, 3].map((episode) => ({ episode })) as unknown as Decision['pack'];
		const of = (download_id: number, reason: string) => [1, 2, 3].map((n) => decision({ slot_id: download_id * 10 + n, download_id, kind: 'show', pack, reason }));
		const [joined] = groupRows([torrent(1), torrent(2)]);
		expect(inReview(joined, [...of(1, 'one'), ...of(2, 'two')]).reviewWhy).toContain('3 of the 3');
	});
});
