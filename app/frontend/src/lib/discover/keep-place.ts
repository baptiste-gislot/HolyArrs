import { snapshot } from '$app/navigation';

/** Back lands where the page was (call while the page is set up). Rows below the hero load late, so the scroll is put back as they arrive. */
export function keepPlace(): void {
	snapshot<number>({
		capture: () => Math.round(scrollY),
		restore: (y) => {
			if (!y) return;
			const until = Date.now() + 4000;
			const path = location.pathname;
			// The first wheel, touch, click or key says the person has taken over.
			let mine = true;
			for (const e of ['wheel', 'touchstart', 'pointerdown', 'keydown']) addEventListener(e, () => (mine = false), { once: true, passive: true });
			const put = () => {
				if (!mine || location.pathname !== path) return; // Scrolled by hand, or gone again before the page was tall enough.
				if (document.documentElement.scrollHeight >= y + innerHeight) return scrollTo({ top: y, behavior: 'instant' });
				if (Date.now() < until) requestAnimationFrame(put);
				else scrollTo({ top: y, behavior: 'instant' });
			};
			put();
			for (const ms of [300, 900]) setTimeout(() => mine && location.pathname === path && Math.abs(scrollY - y) > 4 && document.documentElement.scrollHeight >= y + innerHeight && scrollTo({ top: y, behavior: 'instant' }), ms);
		}
	});
}
