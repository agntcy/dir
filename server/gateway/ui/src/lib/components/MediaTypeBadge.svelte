<script lang="ts">
	import { mediaTypeLabel } from '#lib/utils.ts';

	interface Props {
		type: string;
	}

	let { type }: Props = $props();

	let label = $derived(mediaTypeLabel(type));

	let classes = $derived(
		type.includes('a2a') ? 'bg-accent-teal text-accent-teal-ink' :
		type.includes('mcp') ? 'bg-brand-200 text-brand-600' :
		type.includes('agent-skills') ? 'bg-[#fdeccc] text-[#8a5a06]' :
		type.includes('ai-catalog') ? 'bg-[#e8e3fb] text-[#4b3aa8]' :
		'bg-surface-tag text-ink'
	);
</script>

<span class="inline-flex items-center px-2 py-0.5 rounded-full text-xs font-semibold {classes}">
	{label}
</span>
