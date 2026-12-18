<script lang="ts">
	import type { CatalogEntry, ScanManifest, Signer, SubEntry } from '#lib/types.ts';
	import { fetchAgent, fetchEntryDocument } from '#lib/api.ts';
	import { artifactSize, formatBytes, highestSeverity, isOwnUrl, mediaTypeLabel, shorten, getTrustStatus, getScanManifest, getCatalogEntryScan, getUsageMetrics, formatDownloads, entryDownloadHref, exportFormatForType, extractEntryName, extractEntryVersion, isViewable, readEntryDocument } from '#lib/utils.ts';
	import MediaTypeBadge from './MediaTypeBadge.svelte';
	import ScanBadge from './ScanBadge.svelte';
	import TrustedBadge from './TrustedBadge.svelte';
	import VerifiedBadge from './VerifiedBadge.svelte';

	const SCAN_RESULT_KEY = 'org.agntcy.dir.security.v1.ScanResult';
	const SIGNER_KEY = 'org.agntcy.dir.security.v1.Signer';

	interface Props {
		aicard: CatalogEntry;
		onclose: () => void;
		/** Opens an entry of this catalog in its place. */
		onopen?: (entry: CatalogEntry) => void;
		/** Set when this entry was opened from a catalog: returns to it. */
		back?: { name: string; go: () => void };
	}

	let { aicard: listed, onclose, onopen, back }: Props = $props();

	// The entry as GET /v1/agents/{id} gives it, once loaded: it embeds a nested
	// catalog and adds the artifact's size, each scanner's findings and per-entry
	// verdicts. An entry of another publisher's catalog has none, and stays as listed.
	let detail = $state<CatalogEntry>();
	$effect(() => {
		const id = listed.identifier;
		const ctrl = new AbortController();
		fetchAgent(id, ctrl.signal).then((e) => { if (e.identifier === id) detail = e; }, () => {});
		return () => ctrl.abort();
	});
	let aicard = $derived(detail?.identifier === listed.identifier ? detail : listed);

	let metrics = $derived(getUsageMetrics(aicard));
	let trustStatus = $derived(getTrustStatus(aicard));
	let scanManifest = $derived(getScanManifest(aicard));
	let tags = $derived(aicard.tags || []);
	// A catalog lists entries, each with its own scan; any other entry is one artifact.
	let isCatalog = $derived(aicard.type === 'application/ai-catalog+json');
	let size = $derived(artifactSize(aicard));
	let viewable = $derived(!isCatalog && (!!aicard.data || !!aicard.url) && isViewable(aicard.type));
	// This Directory's own export is reached by Download; another host's link is its source.
	let source = $derived(aicard.url && !isOwnUrl(aicard.url) ? aicard.url : '');

	// A linked catalog is fetched to list its entries; a linked A2A card or MCP
	// document is fetched when View opens it, an embedded one is shown as it is.
	let viewing = $state(false);
	let docUrl = $derived(!aicard.data && (isCatalog || (viewable && viewing)) ? aicard.url || '' : '');
	let fetched = $state<{ url: string; text?: string; error?: string }>();
	let doc = $derived(fetched?.url === docUrl ? fetched : undefined);
	let shown = $derived(aicard.data && !isCatalog ? readEntryDocument(JSON.stringify(aicard.data)) : doc?.text !== undefined ? readEntryDocument(doc.text) : undefined);
	$effect(() => {
		const url = docUrl;
		if (!url) return;
		const ctrl = new AbortController();
		fetchEntryDocument(url, ctrl.signal).then(
			(text) => { fetched = { url, text }; },
			(e) => { if (!ctrl.signal.aborted) fetched = { url, error: e instanceof Error ? e.message : String(e) }; }
		);
		return () => ctrl.abort();
	});

	let entries = $derived(isCatalog ? aicard.data?.entries || shown?.entries || [] : []);
	// An entry named under this one's identifier is one of the record's own artifacts.
	let entryScan = (e: SubEntry) => getCatalogEntryScan(scanManifest, e, !!e.identifier?.startsWith(aicard.identifier + ':'));
	let scans = $derived(entries.map((e) => entryScan(e)));
	let scannedCount = $derived(scans.filter((s) => s && s.status !== 'failed').length);
	let unsafeCount = $derived(scans.filter((s) => s && !s.isSafe && s.status !== 'failed').length);
	let reports = $derived(scanManifest?.reports || []);
	// A catalog opened from another (a sub-catalog) is not a record here: it has its
	// parent's scans, of which it shows those of its own entries.
	let inherited = $derived(isCatalog && detail?.identifier !== listed.identifier);
	let rowIds = $derived(new Set(entries.map((e) => e.identifier)));
	// Each finding with the scanner that reported it, highest severity first as each report lists them.
	let findings = $derived(reports.flatMap((r) => (r.findings || []).map((f) => ({ ...f, scanner: r.scannerType })))
		.filter((f) => !inherited || rowIds.has(f.location)));
	let findingCount = $derived(inherited
		? scans.reduce((n, s) => n + (s?.findingCount ?? s?.reports.reduce((m, r) => m + (r.findingCount ?? 0), 0) ?? 0), 0)
		: reports.reduce((n, r) => n + (r.findingCount ?? r.findings?.length ?? 0), 0));
	let scannerLabel = (t: string) => (t.toUpperCase() === 'SKILL' ? 'Skill' : t.toUpperCase());
	let scannedAt = $derived(reports.map((r) => r.updatedAt || '').sort().at(-1));
	// The Scans line: one verdict for an entry or a catalog, then what it rests on.
	let scanVerdict = $derived(!scanManifest || (isCatalog && scannedCount === 0) ? 'Not scanned' : scanManifest.status === 'failed' ? 'Failed' : (isCatalog ? unsafeCount === 0 : scanManifest.isSafe) ? 'Safe' : 'Unsafe');
	// The highest severity of the verdict (a catalog's: of its entries') and of its findings, INFO included.
	let scanSeverity = $derived(highestSeverity([...(isCatalog ? scans.map((s) => s?.maxSeverity || 'NONE') : [scanManifest?.maxSeverity || 'NONE']), ...findings.map((f) => f.severity)]));
	let scanDetail = $derived(scanVerdict === 'Not scanned' || scanVerdict === 'Failed' ? '' : [
		isCatalog ? `${unsafeCount} of ${entries.length} entries unsafe` : '',
		`${findingCount} finding${findingCount === 1 ? '' : 's'}`
	].filter(Boolean).join(' · '));
	// A finding of a catalog is located at one of its entries: named as its row is.
	let entryName = (identifier: string) => {
		const entry = entries.find((e) => e.identifier === identifier);
		return entry ? extractEntryName(entry) : identifier;
	};
	// One row per signature this Directory verified, with its signer.
	let signatures = $derived((aicard.trustManifests || []).flatMap((tm) =>
		(tm.attestations || []).map((a) => ({ ...a, signer: tm.extensions?.[SIGNER_KEY] as Signer | undefined }))));
	let keys = $derived(signatures.filter((x) => x.signer?.identity?.startsWith('did:key:')).length);
	let signDetail = $derived([keys ? `${keys} key${keys === 1 ? '' : 's'}` : '', signatures.length - keys ? `${signatures.length - keys} keyless` : ''].filter(Boolean).join(' · '));

	function openEntry(entry: SubEntry, scan: ScanManifest | null) {
		if (!onopen || !entry.identifier) return;
		onopen({
			identifier: entry.identifier,
			displayName: entry.displayName || entry.identifier,
			type: entry.type || '',
			url: entry.url,
			data: entry.data,
			digest: entry.digest,
			version: extractEntryVersion(entry) === '-' ? undefined : extractEntryVersion(entry),
			// A sub-catalog opens with this catalog's scans, which hold its entries' verdicts.
			extensions: entry.type === 'application/ai-catalog+json' && scanManifest
				? { ...entry.extensions, [SCAN_RESULT_KEY]: scanManifest }
				: scan ? { ...entry.extensions, [SCAN_RESULT_KEY]: scan } : entry.extensions
		});
	}

	function handleBackdrop(e: MouseEvent) {
		if (e.target === e.currentTarget) onclose();
	}

	function handleKeydown(e: KeyboardEvent) {
		if (e.key === 'Escape') onclose();
	}

	function sevClass(sev: string): string {
		switch (sev) {
			case 'CRITICAL': return 'bg-red-100 text-red-700';
			case 'HIGH': return 'bg-orange-100 text-orange-700';
			case 'MEDIUM': return 'bg-amber-100 text-amber-700';
			case 'LOW': return 'bg-blue-100 text-blue-700';
			default: return 'bg-emerald-100 text-emerald-700';
		}
	}
</script>

<svelte:window onkeydown={handleKeydown} />

{#snippet badge(label: string, tone: 'good' | 'bad' | 'none')}
	<span class="px-2 py-0.5 rounded-full font-semibold {tone === 'good' ? 'bg-emerald-100 text-emerald-700' : tone === 'bad' ? 'bg-red-100 text-red-700' : 'bg-surface-tag text-ink-medium'}">{label}</span>
{/snippet}

{#snippet caret(shown: boolean)}
	<svg class="w-3 h-3 flex-shrink-0 transition-transform group-open:rotate-90 {shown ? 'text-ink-medium' : 'invisible'}" fill="none" stroke="currentColor" viewBox="0 0 24 24"><path stroke-linecap="round" stroke-linejoin="round" stroke-width="2.5" d="M9 5l7 7-7 7"/></svg>
{/snippet}

{#snippet download(href: string, type: string, name: string)}
	{@const exp = exportFormatForType(type)}
	<a {href} download={name.replace(/[^a-z0-9_-]/gi, '_') + '.' + exp.ext} target="_blank" rel="noopener noreferrer"
		onclick={(e) => e.stopPropagation()}
		class="inline-flex items-center gap-1 px-2.5 py-1 text-xs font-semibold text-brand-600 bg-brand-200 rounded hover:bg-brand-300 transition">
		<svg class="w-3.5 h-3.5" fill="none" stroke="currentColor" viewBox="0 0 24 24"><path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M4 16v1a3 3 0 003 3h10a3 3 0 003-3v-1m-4-4l-4 4m0 0l-4-4m4 4V4"/></svg>
		{exp.label}
	</a>
{/snippet}

<!-- svelte-ignore a11y_click_events_have_key_events a11y_no_static_element_interactions -->
<div class="fixed inset-0 z-50 flex items-center justify-center p-4 bg-[rgba(209,219,246,0.4)]" onclick={handleBackdrop}>
	<div class="bg-surface-light rounded-card shadow-2xl w-full max-w-2xl max-h-[85vh] flex flex-col overflow-hidden border border-line">
		<div class="flex items-start justify-between px-6 py-4 border-b border-line">
			<div class="min-w-0 flex-1 mr-4">
				{#if back}
					<button onclick={back.go} class="inline-flex items-center gap-1 mb-1 text-xs font-semibold text-brand-600 hover:underline max-w-full">
						<svg class="w-3.5 h-3.5 flex-shrink-0" fill="none" stroke="currentColor" viewBox="0 0 24 24"><path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M15 19l-7-7 7-7"/></svg>
						<span class="truncate">{back.name}</span>
					</button>
				{/if}
				<div class="flex items-center gap-2">
					<h2 class="text-lg font-semibold text-ink-strong truncate">{aicard.displayName || 'Unnamed AI card'}</h2>
					<MediaTypeBadge type={aicard.type} />
					{#if trustStatus?.trusted}
						<TrustedBadge />
					{/if}
					{#if trustStatus?.verified}
						<VerifiedBadge />
					{/if}
					{#if scanManifest}
						<ScanBadge scan={scanManifest} />
					{/if}
				</div>
				<p class="text-sm text-ink-weak mt-0.5 break-all select-all cursor-text">{aicard.identifier || ''}</p>
			</div>
			<button class="p-1.5 rounded hover:bg-surface-strong transition flex-shrink-0" onclick={onclose} aria-label="Close">
				<svg class="w-5 h-5 text-ink-medium" fill="none" stroke="currentColor" viewBox="0 0 24 24">
					<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M6 18L18 6M6 6l12 12"/>
				</svg>
			</button>
		</div>

		<div class="flex-1 overflow-y-auto px-6 py-5 space-y-5">
			<div class="space-y-2">
				<p class="text-sm text-ink">{aicard.description || 'No description available.'}</p>
				{#if tags.length}
					<div class="flex flex-wrap gap-1.5">
						{#each tags as tag}
							<span class="inline-flex items-center px-2.5 py-1 rounded-full text-xs font-semibold bg-surface-tag text-ink break-all">{tag}</span>
						{/each}
					</div>
				{/if}
			</div>

			<div class="grid grid-cols-2 sm:grid-cols-4 gap-x-6 gap-y-3 text-sm border border-line rounded-card p-4 bg-surface-strong">
				<div>
					<span class="font-semibold text-ink-medium text-xs uppercase tracking-wide">Version</span>
					<p class="text-ink-strong mt-0.5 font-medium">{aicard.version || 'N/A'}</p>
				</div>
				<div>
					<span class="font-semibold text-ink-medium text-xs uppercase tracking-wide">Updated</span>
					<p class="text-ink-strong mt-0.5 font-medium">{aicard.updatedAt ? new Date(aicard.updatedAt).toLocaleDateString() : 'N/A'}</p>
				</div>
				<div>
					<span class="font-semibold text-ink-medium text-xs uppercase tracking-wide">Pulls</span>
					<p class="text-ink-strong mt-0.5 font-medium">{metrics ? formatDownloads(metrics.pullCount) : '—'}</p>
				</div>
				<div>
					<span class="font-semibold text-ink-medium text-xs uppercase tracking-wide">Providers</span>
					<p class="text-ink-strong mt-0.5 font-medium">{metrics ? `${metrics.providerCount} node${metrics.providerCount !== 1 ? 's' : ''}` : '—'}</p>
				</div>
			</div>

			<!-- What it is: one artifact, or a catalog of them -->
			<div class="rounded-card border border-line p-4">
				<div class="flex items-center justify-between mb-3">
					<span class="font-semibold text-ink-strong text-sm">{isCatalog ? 'Catalog' : 'Artifact'}</span>
					<div class="flex items-center gap-2">
						{#if viewable}
							<button onclick={() => (viewing = !viewing)}
								class="inline-flex items-center gap-1 px-2.5 py-1 text-xs font-semibold text-ink-strong bg-surface-strong border border-line rounded hover:bg-surface-tag transition">
								{viewing ? 'Hide' : 'View'}
							</button>
						{/if}
						{#if entryDownloadHref(aicard)}{@render download(entryDownloadHref(aicard), aicard.type, aicard.displayName || 'artifact')}{/if}
					</div>
				</div>
				<dl class="grid grid-cols-[5rem_minmax(0,1fr)] gap-y-1.5 text-sm">
					<dt class="text-ink-medium">Type</dt>
					<dd class="text-ink-strong">{mediaTypeLabel(aicard.type)} <span class="text-ink-medium">({aicard.type})</span></dd>
					<dt class="text-ink-medium">Digest</dt>
					<dd class="text-ink-strong font-mono text-xs leading-5 truncate select-all" title={aicard.digest}>{aicard.digest || '—'}</dd>
					<dt class="text-ink-medium">Size</dt>
					<dd class="text-ink-strong">{size !== null ? formatBytes(size) : '—'}</dd>
					{#if source}
						<dt class="text-ink-medium">Source</dt>
						<dd class="truncate"><a href={source} target="_blank" rel="noopener noreferrer" title={source} class="text-brand-600 hover:underline">{source}</a></dd>
					{/if}
				</dl>
				{#if viewing}
					<div class="mt-3">
						{#if shown}
							<pre class="bg-gray-900 text-gray-100 rounded-lg p-4 text-xs overflow-x-auto max-h-72 overflow-y-auto"><code>{shown.text}</code></pre>
						{:else if doc?.error}
							<p class="text-sm text-ink-weak">Could not load the document: {doc.error}</p>
						{:else}
							<p class="text-sm text-ink-weak">Loading…</p>
						{/if}
					</div>
				{/if}
			</div>

			<!-- The sections, one after the other: each title says what it holds -->
			<div class="space-y-2">
				<!-- Signatures this Directory verified over the record (dirctl sign) -->
				<details class="group rounded-card border border-line">
					<summary class="flex items-center gap-2 px-3 py-2 text-xs select-none {signatures.length ? 'cursor-pointer' : 'pointer-events-none'}">
						{@render caret(signatures.length > 0)}
						<span class="font-semibold text-ink-strong text-sm">Signatures</span>
						{@render badge(signatures.length ? 'Verified' : 'Not verified', signatures.length ? 'good' : 'none')}
						{#if signDetail}<span class="text-ink-medium">{signDetail}</span>{/if}
					</summary>
					{#if signatures.length}
						<ul class="px-3 pb-2 space-y-1.5">
							{#each signatures as sig}
								<li class="flex items-center gap-1.5 border-t border-line/70 pt-1.5 text-xs text-ink-medium min-w-0">
									{#if sig.signer?.identity?.startsWith('did:key:')}
										Key <span class="font-mono text-ink-strong truncate min-w-0" title={sig.signer.identity}>{shorten(sig.signer.identity)}</span>
									{:else}
										Keyless <span class="font-mono text-ink-strong truncate min-w-0" title={sig.signer?.identity}>{sig.signer?.identity?.replace(/^mailto:/, '')}</span>
										{#if sig.signer?.issuer}via <span class="font-mono text-ink-strong truncate min-w-0" title={sig.signer.issuer}>{sig.signer.issuer}</span>{/if}
									{/if}
									{#if sig.uri}
										<a href={sig.uri} target="_blank" rel="noopener noreferrer" title={sig.digest} class="ml-auto flex-shrink-0 text-brand-600 hover:underline">Signature{#if sig.size}{` · ${formatBytes(sig.size)}`}{/if}</a>
									{/if}
								</li>
							{/each}
						</ul>
					{/if}
				</details>
				<!-- Scans: one verdict by the title, the findings below -->
				<details class="group rounded-card border border-line">
					<summary class="flex items-center gap-2 px-3 py-2 text-xs select-none {findings.length ? 'cursor-pointer' : 'pointer-events-none'}">
						{@render caret(findings.length > 0)}
						<span class="font-semibold text-ink-strong text-sm">Scans</span>
						{@render badge(scanVerdict, scanVerdict === 'Safe' ? 'good' : scanVerdict === 'Unsafe' ? 'bad' : 'none')}
						{#if scanDetail && scanSeverity !== 'NONE'}<span class="px-2 py-0.5 rounded-full font-semibold {sevClass(scanSeverity)}">{scanSeverity.charAt(0) + scanSeverity.slice(1).toLowerCase()}</span>{/if}
						{#if scanDetail}<span class="text-ink-medium truncate min-w-0">{scanDetail}</span>{/if}
						{#if scannedAt}<span class="ml-auto flex-shrink-0 text-ink-weak">{new Date(scannedAt).toLocaleDateString()}</span>{/if}
					</summary>
					{#if findings.length > 0}
						<ul class="px-3 pb-2 space-y-1">
							{#each findings as f}
								<li class="flex gap-2 border-t border-line/70 pt-1 text-xs">
									<span class="flex-shrink-0 px-1.5 rounded font-semibold {sevClass(f.severity)}">{f.severity}</span>
									<span class="text-ink break-words">{#if f.location && isCatalog}<span class="font-semibold">{entryName(f.location)}</span>{' · '}{/if}{f.message}</span>
									{#if reports.length > 1}<span class="ml-auto flex-shrink-0 text-ink-weak">{scannerLabel(f.scanner)}</span>{/if}
								</li>
							{/each}
						</ul>
					{/if}
				</details>
				{#if isCatalog}
					<!-- Its entries, each with its scan; a row opens the entry -->
					<details class="group rounded-card border border-line" open>
						<summary class="flex items-center gap-2 px-3 py-2 text-xs select-none cursor-pointer">
							{@render caret(true)}
							<span class="font-semibold text-ink-strong text-sm">Entries</span>
							{#if entries.length > 0}<span class="text-ink-medium">{entries.length} entr{entries.length === 1 ? 'y' : 'ies'}</span>{/if}
						</summary>
						<div class="px-3 pb-2">
						{#if entries.length > 0}
							<table class="w-full text-left">
								<thead>
									<tr class="text-xs text-ink-medium uppercase tracking-wide">
										<th class="pb-2 font-semibold">Name</th>
										<th class="pb-2 font-semibold">Version</th>
										<th class="pb-2 font-semibold">Type</th>
										<th class="pb-2 font-semibold">Scan</th>
										<th class="pb-2 font-semibold text-right">Export</th>
									</tr>
								</thead>
								<tbody>
									{#each entries as entry, i}
										{@const scan = scans[i]}
										{@const href = entryDownloadHref(entry)}
										{@const name = extractEntryName(entry)}
										<tr class="border-t border-line/70 {onopen && entry.identifier ? 'cursor-pointer hover:bg-surface-strong' : ''}"
											onclick={() => openEntry(entry, scan)}
											title={entry.identifier}>
											<td class="py-2 pr-3 text-sm text-ink-strong">{name}</td>
											<td class="py-2 pr-3 text-sm text-ink-medium">{extractEntryVersion(entry)}</td>
											<td class="py-2 pr-3"><MediaTypeBadge type={entry.type || ''} /></td>
											<td class="py-2 pr-3">
												{#if scan}
													<ScanBadge {scan} />
												{:else}
													<span class="text-xs text-ink-weak" title="This entry has no scan, for example because it has nothing to scan">Not scanned</span>
												{/if}
											</td>
											<td class="py-2 text-right">
												{#if href}{@render download(href, entry.type || '', name)}{/if}
											</td>
										</tr>
									{/each}
								</tbody>
							</table>
						{:else}
							<span class="text-sm text-ink-weak">{docUrl && !doc ? 'Loading…' : doc?.error ? `Could not load the catalog: ${doc.error}` : 'No entries'}</span>
						{/if}
						</div>
					</details>
				{/if}
			</div>
		</div>
	</div>
</div>
