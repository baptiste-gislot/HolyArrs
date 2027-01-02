<script lang="ts">
	import { page } from '$app/state';
	import type { Snippet } from 'svelte';

	let { children }: { children: Snippet } = $props();
</script>

<!-- One person to the next keeps this route, so the page starts over for each id. -->
{#key page.params.id}{@render children()}{/key}
