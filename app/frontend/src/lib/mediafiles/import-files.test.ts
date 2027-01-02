import { afterEach, describe, expect, it } from 'vitest';
import en from '../core/i18n/messages/en/server-lines.json';
import { lang } from '../core/i18n/i18n.svelte.ts';
import { blocker, episodeCode, itemsFor, pickLine, resultLine, startPick, startTicked, oneTickPerPlace, rematched, filled, placeKey, type ByHandFile } from './import-files.ts';

const show = (over: Partial<ByHandFile> = {}): ByHandFile => ({
	path: '/dl/a/Copper.Valley.S01E02.mkv',
	name: 'a/Copper.Valley.S01E02.mkv',
	size: 10,
	kind: 'video',
	guess: { title_id: 7, title_name: 'Copper Valley', title_kind: 'show', year: 2025, version_id: 3, season: 1, episode: 2, confidence: 1 },
	...over
});

const start = { value: lang.value, words: lang.words };
afterEach(() => {
	lang.value = start.value;
	lang.words = start.words;
});

describe('import files by hand', () => {
	it('starts from the guess', () => {
		const p = startPick(show());
		expect(pickLine(p)).toBe('Copper Valley (2025) · S01E02');
		expect(startPick(show({ guess: { confidence: 0 } }))).toBeNull();
		expect(pickLine(null)).toBe('No match yet');
	});

	it('names episodes', () => {
		expect(episodeCode(1, 2)).toBe('S01E02');
		expect(episodeCode(undefined, 2)).toBe('');
	});

	it('says why a file cannot go', () => {
		const f = show();
		expect(blocker(f, startPick(f))).toBe('');
		expect(blocker(f, null)).toMatch(/Pick the movie/);
		expect(blocker(f, { ...startPick(f)!, episode: undefined })).toMatch(/season and episode/);
		expect(blocker(f, { ...startPick(f)!, has_file: true })).toMatch(/already has a file/);
		expect(blocker(f, { ...startPick(f)!, has_file: true, replace: true })).toBe('');
		expect(blocker(show({ in_library: true }), startPick(f))).toMatch(/Library/);
	});

	it('ticks only sure guesses', () => {
		const f = show();
		expect(startTicked(f, startPick(f))).toBe(true);
		const unsure = show({ guess: { ...show().guess, confidence: 0.4 } });
		expect(startTicked(unsure, startPick(unsure))).toBe(false);
	});

	it('builds the request from ticked files', () => {
		const a = show();
		const b = show({ path: '/dl/movie.mkv', guess: { title_id: 9, title_name: 'Dune', title_kind: 'movie', confidence: 1 } });
		const c = show({ path: '/dl/c.mkv' });
		const picks = { [a.path]: startPick(a), [b.path]: startPick(b), [c.path]: null };
		const items = itemsFor([a, b, c], picks, { [a.path]: true, [b.path]: true, [c.path]: true });
		expect(items).toEqual([
			{ path: a.path, title_id: 7, version_id: 3, season: 1, episode: 2, mode: 'copy' },
			{ path: b.path, title_id: 9, mode: 'copy' }
		]);
	});

	it('sends replace only for a file that has one', () => {
		const a = show({ path: '/dl/movie.mkv', guess: { title_id: 9, title_name: 'Dune', title_kind: 'movie', confidence: 1, has_file: true } });
		const b = show({ path: '/dl/other.mkv', guess: { title_id: 8, title_name: 'Arrival', title_kind: 'movie', confidence: 1 } });
		const picks = { [a.path]: { ...startPick(a)!, replace: true }, [b.path]: { ...startPick(b)!, replace: true } };
		expect(itemsFor([a, b], picks, { [a.path]: true, [b.path]: true })).toEqual([
			{ path: a.path, title_id: 9, replace: true, mode: 'copy' },
			{ path: b.path, title_id: 8, mode: 'copy' }
		]);
		expect(itemsFor([a], { [a.path]: startPick(a) }, { [a.path]: true })).toEqual([]);
	});

	it('words results', () => {
		expect(resultLine({ path: 'x', outcome: 'placed', placed_by: 'hardlink' })).toBe('Added to the Library (no extra space used)');
		expect(resultLine({ path: 'x', outcome: 'placed', placed_by: 'copy' })).toBe('Copied to the Library (uses extra space)');
		expect(resultLine({ path: 'x', outcome: 'refused', error: 'nope' })).toBe('Not imported: nope');
		expect(resultLine({ path: 'x', outcome: 'placed', placed_by: 'move' })).toBe('Moved to the Library');
	});

	it('sends the chosen way to place each file', () => {
		const a = show({ path: '/dl/movie.mkv', guess: { title_id: 9, title_name: 'Dune', title_kind: 'movie', confidence: 1 } });
		const picks = { [a.path]: startPick(a) };
		for (const [mode, want] of [[undefined, 'copy'], ['copy', 'copy'], ['move', 'move']] as const) {
			expect(itemsFor([a], picks, { [a.path]: true }, mode)).toEqual([{ path: a.path, title_id: 9, mode: want }]);
		}
	});

	const song = (over: Partial<ByHandFile> = {}): ByHandFile => ({
		path: '/in/Brad Paisley/Part II (2001)/03.flac',
		name: '03.flac',
		size: 10,
		kind: 'audio',
		guess: { title_id: 4, title_name: 'Brad Paisley', title_kind: 'artist', version_id: 5, album_id: 6, album_name: 'Part II', album_year: 2001, disc: 1, track: 3, track_name: "I'm Gonna Miss Her", slot_id: 33, confidence: 1 },
		...over
	});

	it('matches music to an artist, album and track', () => {
		const f = song();
		const p = startPick(f);
		expect(pickLine(p)).toBe("Brad Paisley · Part II (2001) · 03 I'm Gonna Miss Her");
		expect(blocker(f, p)).toBe('');
		expect(startTicked(f, p)).toBe(true);
		expect(itemsFor([f], { [f.path]: p }, { [f.path]: true })).toEqual([{ path: f.path, title_id: 4, slot_id: 33, mode: 'copy' }]);
		const half = song({ guess: { title_id: 4, title_name: 'Brad Paisley', title_kind: 'artist', confidence: 0, reason: 'no_album', detail: 'Mud on the Tires' } });
		expect(pickLine(startPick(half))).toBe('Brad Paisley · pick the album');
		expect(blocker(half, startPick(half))).toBe('Brad Paisley has no album called Mud on the Tires in the Library. Pick the album.');
		expect(startTicked(half, startPick(half))).toBe(false);
		expect(itemsFor([half], { [half.path]: startPick(half) }, { [half.path]: true })).toEqual([]);
	});

	it('says why a music file has no match', () => {
		const none = (reason: string, detail = '') => blocker(song({ guess: { confidence: 0, reason, detail } }), null);
		expect(none('no_artist', 'Nobody')).toBe('No artist called Nobody is in the Library. Add the artist first, or pick one.');
		expect(none('no_artist')).toBe('Pick the artist, album and track.');
		expect(none('no_facts')).toBe('The file has no tags and its folders name no artist. Pick the artist, album and track.');
		const track = song({ guess: { ...song().guess, slot_id: undefined, track: undefined, track_name: undefined, reason: 'no_track' } });
		expect(blocker(track, startPick(track))).toBe('No track on Part II matches this file. Pick the track.');
		expect(pickLine(startPick(track))).toBe('Brad Paisley · Part II (2001) · pick the track');
		const filled = song({ guess: { ...song().guess, has_file: true } });
		expect(blocker(filled, startPick(filled))).toMatch(/already has a file/);
		expect(itemsFor([filled], { [filled.path]: { ...startPick(filled)!, replace: true } }, { [filled.path]: true })).toEqual([{ path: filled.path, title_id: 4, slot_id: 33, replace: true, mode: 'copy' }]);
	});
	it('ticks only the best of two files guessed onto the same track', () => {
		const mp3 = song({ path: '/in/a/03.mp3', size: 5, guess: { ...song().guess, confidence: 0.8 } });
		const flac = song({ path: '/in/a/03.flac', size: 30, guess: { ...song().guess, confidence: 0.8 } });
		const other = song({ path: '/in/a/04.flac', guess: { ...song().guess, slot_id: 34 } });
		const files = [mp3, flac, other];
		const picks = Object.fromEntries(files.map((f) => [f.path, startPick(f)]));
		const ticked = Object.fromEntries(files.map((f) => [f.path, startTicked(f, picks[f.path])]));
		oneTickPerPlace(files, picks, ticked);
		expect(ticked).toEqual({ [mp3.path]: false, [flac.path]: true, [other.path]: true });
		const sure = song({ path: '/in/b/03.mp3', size: 1, guess: { ...song().guess, confidence: 1 } });
		const t2 = { [flac.path]: true, [sure.path]: true };
		oneTickPerPlace([flac, sure], { [flac.path]: picks[flac.path], [sure.path]: startPick(sure) }, t2);
		expect(t2).toEqual({ [flac.path]: false, [sure.path]: true });
	});

	it('ticks only the best of two video files going to the same episode or movie', () => {
		const ep1080: ByHandFile = {
			path: '/in/Copper.Valley.S01E01.1080p.WEB-DL.mkv',
			name: 'Copper.Valley.S01E01.1080p.WEB-DL.mkv',
			size: 5000,
			kind: 'video',
			quality: '1080p_web',
			guess: { title_id: 1, title_name: 'Copper Valley', title_kind: 'show', version_id: 10, season: 1, episode: 1, confidence: 0.9 }
		};
		const ep2160: ByHandFile = {
			...ep1080,
			path: '/in/Copper.Valley.S01E01.2160p.WEB-DL.mkv',
			name: 'Copper.Valley.S01E01.2160p.WEB-DL.mkv',
			size: 2000,
			quality: '2160p_web'
		};
		const epOtherVer: ByHandFile = { ...ep1080, path: '/in/v2/Copper.Valley.S01E01.1080p.WEB-DL.mkv', guess: { ...ep1080.guess, version_id: 11 } };
		const ep2: ByHandFile = { ...ep1080, path: '/in/Copper.Valley.S01E02.1080p.WEB-DL.mkv', guess: { ...ep1080.guess, episode: 2 } };
		const files = [ep1080, ep2160, epOtherVer, ep2];
		const picks = Object.fromEntries(files.map((f) => [f.path, startPick(f)]));
		const ticked = Object.fromEntries(files.map((f) => [f.path, startTicked(f, picks[f.path])]));
		oneTickPerPlace(files, picks, ticked);
		expect(ticked).toEqual({ [ep1080.path]: false, [ep2160.path]: true, [epOtherVer.path]: true, [ep2.path]: true });

		// Equal quality breaks ties by size; movies deduplicate per version too.
		const movSmall: ByHandFile = {
			path: '/in/Film.1080p.WEB-DL.mkv',
			name: 'Film.1080p.WEB-DL.mkv',
			size: 1000,
			kind: 'video',
			quality: '1080p_web',
			guess: { title_id: 2, title_name: 'Film', title_kind: 'movie', version_id: 20, confidence: 0.9 }
		};
		const movBig: ByHandFile = { ...movSmall, path: '/in/Film.1080p.WEB-DL.big.mkv', size: 3000 };
		const movPicks = { [movSmall.path]: startPick(movSmall), [movBig.path]: startPick(movBig) };
		const movTicked = { [movSmall.path]: true, [movBig.path]: true };
		oneTickPerPlace([movSmall, movBig], movPicks, movTicked);
		expect(movTicked).toEqual({ [movSmall.path]: false, [movBig.path]: true });
	});

	it('leaves the ticks of a title with more Versions alone', () => {
		const film = (name: string, quality: string): ByHandFile => ({ path: `/in/${name}`, name, size: 1, kind: 'video', quality, guess: { title_id: 2, title_name: 'Film', title_kind: 'movie', version_id: 20, more_versions: true, confidence: 0.9 } });
		const files = [film('hd.mkv', '1080p_web'), film('uhd.mkv', '2160p_web')];
		const picks = Object.fromEntries(files.map((f) => [f.path, startPick(f)]));
		const ticked = { '/in/hd.mkv': true, '/in/uhd.mkv': true };
		oneTickPerPlace(files, picks, ticked);
		oneTickPerPlace(files, picks, ticked, '/in/hd.mkv');
		filled(files, picks, ticked, '/in/hd.mkv');
		expect(ticked).toEqual({ '/in/hd.mkv': true, '/in/uhd.mkv': true });
		expect(itemsFor(files, picks, ticked).map((x) => x.version_id)).toEqual([20, 20]);
	});

	it('keeps one tick among files the person put on the same Version, and leaves the guessed one alone', () => {
		const film = (name: string, quality: string): ByHandFile => ({ path: `/in/${name}`, name, size: 1, kind: 'video', quality, guess: { title_id: 2, title_name: 'Film', title_kind: 'movie', version_id: 20, more_versions: true, confidence: 0.9 } });
		const files = [film('hd.mkv', '1080p_web'), film('uhd-a.mkv', '2160p_web'), film('uhd-b.mkv', '2160p_web')];
		const picks = Object.fromEntries(files.map((f) => [f.path, startPick(f)]));
		const ticked: Record<string, boolean> = Object.fromEntries(files.map((f) => [f.path, true]));
		for (const path of ['/in/uhd-a.mkv', '/in/uhd-b.mkv']) {
			const was = placeKey(picks[path]);
			picks[path] = { title_id: 2, title_name: 'Film', title_kind: 'movie', version_id: 21 }; // as Change sets it
			rematched(files, picks, ticked, path, was);
		}
		expect(ticked).toEqual({ '/in/hd.mkv': true, '/in/uhd-a.mkv': false, '/in/uhd-b.mkv': true });
	});

	it('a better quality does not untick the surer match', () => {
		const film = (name: string, quality: string, confidence: number): ByHandFile => ({ path: `/in/${name}`, name, size: 1, kind: 'video', quality, guess: { title_id: 2, title_name: 'Film', title_kind: 'movie', version_id: 20, confidence } });
		const unsure = film('Film.2023.2160p.mkv', '2160p_web', 0.7);
		const sure = film('Film.2024.1080p.mkv', '1080p_web', 1);
		for (const files of [[unsure, sure], [sure, unsure]]) {
			const picks = Object.fromEntries(files.map((f) => [f.path, startPick(f)]));
			const ticked = { [unsure.path]: true, [sure.path]: true };
			oneTickPerPlace(files, picks, ticked);
			expect(ticked).toEqual({ [unsure.path]: false, [sure.path]: true });
		}
	});

	it('keeps the file the person just chose, also when it is the worse one', () => {
		const good: ByHandFile = {
			path: '/in/Film.2160p.mkv',
			name: 'Film.2160p.mkv',
			size: 3000,
			kind: 'video',
			quality: '2160p_web',
			guess: { title_id: 2, title_name: 'Film', title_kind: 'movie', version_id: 20, confidence: 0.9 }
		};
		const worse: ByHandFile = { ...good, path: '/in/Film.1080p.mkv', quality: '1080p_web' };
		const other: ByHandFile = { ...good, path: '/in/Film.720p.mkv', quality: '720p_web' };
		const picks = Object.fromEntries([other, worse, good].map((f) => [f.path, startPick(f)]));
		for (const keep of [other, worse, good]) {
			const ticked = { [other.path]: false, [worse.path]: false, [good.path]: true, [keep.path]: true };
			oneTickPerPlace([other, worse, good], picks, ticked, keep.path);
			expect(Object.keys(ticked).filter((k) => ticked[k])).toEqual([keep.path]);
		}
	});

	it('after Change, ticks the place the file left again, for a song and for a film', () => {
		const film = (name: string, quality: string, version_id = 20): ByHandFile => ({ path: `/in/${name}`, name, size: 1, kind: 'video', quality, guess: { title_id: 2, title_name: 'Film', title_kind: 'movie', version_id, confidence: 0.9 } });
		const hd = film('hd.mkv', '1080p_web');
		const uhd = film('uhd.mkv', '2160p_web');
		const flac = song({ path: '/in/a/03.flac', size: 30, guess: { ...song().guess, confidence: 0.8 } });
		const mp3 = song({ path: '/in/a/03.mp3', size: 5, guess: { ...song().guess, confidence: 1 } });
		for (const [best, other, to] of [[uhd, hd, { version_id: 21 }], [mp3, flac, { slot_id: 34 }]] as const) {
			const files = [best, other];
			const picks = Object.fromEntries(files.map((f) => [f.path, startPick(f)]));
			const ticked: Record<string, boolean> = { [best.path]: true, [other.path]: false };
			const was = placeKey(picks[best.path]);
			picks[best.path] = { ...picks[best.path]!, ...to };
			rematched(files, picks, ticked, best.path, was);
			expect(ticked).toEqual({ [best.path]: true, [other.path]: true });
		}
	});

	it('keeps the file just matched onto a place a better one holds', () => {
		for (const [better, worse] of [
			[song({ path: '/in/a/03.flac', size: 30 }), song({ path: '/in/a/04.mp3', size: 5, guess: { ...song().guess, slot_id: 34, confidence: 0.5 } })],
			[{ path: '/in/e1.mkv', name: 'e1.mkv', size: 9, kind: 'video', quality: '2160p_web', guess: { title_id: 1, title_name: 'S', title_kind: 'show', version_id: 1, season: 1, episode: 1, confidence: 1 } } as ByHandFile, { path: '/in/e2.mkv', name: 'e2.mkv', size: 1, kind: 'video', quality: '720p_web', guess: { title_id: 1, title_name: 'S', title_kind: 'show', version_id: 1, season: 1, episode: 2, confidence: 1 } } as ByHandFile]
		]) {
			const files = [better, worse];
			const picks = Object.fromEntries(files.map((f) => [f.path, startPick(f)]));
			const ticked: Record<string, boolean> = { [better.path]: true, [worse.path]: true };
			const was = placeKey(picks[worse.path]);
			picks[worse.path] = { ...picks[better.path]! };
			rematched(files, picks, ticked, worse.path, was);
			expect(ticked).toEqual({ [better.path]: false, [worse.path]: true });
		}
	});

	it('asks for Replace on the files left out once their place is filled', () => {
		const a = song({ path: '/in/a/03.flac', size: 30 });
		const b = song({ path: '/in/a/03.mp3', size: 5 });
		const picks = { [a.path]: startPick(a), [b.path]: startPick(b) };
		const ticked = { [a.path]: false, [b.path]: false };
		filled([a, b], picks, ticked, a.path);
		expect(picks[b.path]!.has_file).toBe(true);
		expect(blocker(b, picks[b.path])).toMatch(/already has a file/);
	});

	it('says why a file failed in the picked language', () => {
		lang.value = 'fr';
		lang.words = { ...(en as Record<string, string>), 'server.importer.the-file-could-not-be-placed-2': 'le fichier ne peut pas être placé' };
		expect(resultLine({ path: 'x', outcome: 'failed', error: 'the file could not be placed' })).toContain('le fichier ne peut pas être placé');
		lang.words = { ...(en as Record<string, string>), 'server.importer.hardlink-not-possible': 'lien physique impossible : {why}' };
		expect(resultLine({ path: 'x', outcome: 'placed', placed_by: 'copy', error: 'hardlink not possible: link a b: x' })).toContain('lien physique impossible : link a b: x');
	});
});
