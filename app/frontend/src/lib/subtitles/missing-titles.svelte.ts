// The movies and shows with a missing subtitle: one list for the title filter and, on a phone, for the page itself.
import { api, message } from '#lib/core/api.ts';
import { oncePer, type MissingTitle } from './api.ts';

const REST = 30_000;

export class MissingTitles {
	list = $state.raw<MissingTitle[]>([]);
	loaded = $state(false);
	/** Why it could not be read; a failed refresh keeps the list it had, with no note. */
	failed = $state('');
	#reading = false;
	#again = false;
	#at = 0;
	#visit = new AbortController();
	#later = oncePer(() => (this.#reading ? (this.#again = true) : void this.read()), REST);

	// One read at a time; a refresh asked for meanwhile runs after it.
	async read() {
		if (this.#reading) return;
		this.#reading = true;
		this.#at = Date.now();
		this.#later.stop();
		try {
			this.list = (await api.get<{ titles: MissingTitle[] }>('/subtitles/missing?titles_only=1', this.#visit.signal)).titles;
			this.loaded = true;
			this.failed = '';
		} catch (e) {
			if (!this.#visit.signal.aborted && !this.loaded) this.failed = message(e);
		}
		this.#reading = false;
		if (!this.#again || this.#visit.signal.aborted) return;
		this.#again = false;
		void this.read();
	}
	/** Reads it again after the rows changed, if anything asked for it before; at most once in 30 seconds, as a big library's list is heavy. */
	soon() {
		if (!this.loaded && !this.#reading && !this.failed) return;
		if (Date.now() - this.#at >= REST) void this.read();
		else this.#later.soon();
	}
	stop() {
		this.#later.stop();
		this.#visit.abort();
	}
}
