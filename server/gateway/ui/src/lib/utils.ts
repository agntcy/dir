import type { CatalogEntry, ScanManifest, SubEntry, ExportFormat, UsageMetrics, TrustStatus } from './types';
import { TRUST_STATUS_METADATA_KEY } from './types';

const SCAN_RESULT_EXTENSION_KEY = 'org.agntcy.dir.security.v1.ScanResult';

function readScanManifest(extensions: Record<string, unknown> | undefined): ScanManifest | null {
	const sm = extensions?.[SCAN_RESULT_EXTENSION_KEY] as ScanManifest | undefined;
	if (!sm || !Array.isArray(sm.reports) || sm.reports.length === 0) return null;
	return sm;
}

export function getScanManifest(aicard: CatalogEntry): ScanManifest | null {
	return readScanManifest(aicard.extensions);
}

/** The registry's scan of one AI Catalog entry, or null when it was not scanned. */
export function getEntryScanManifest(entry: SubEntry): ScanManifest | null {
	return readScanManifest(entry.extensions);
}

export function hasScanManifest(aicard: CatalogEntry): boolean {
	return getScanManifest(aicard) !== null;
}

/** The short name a media type's badge shows, such as "MCP" or "markdown". */
export function mediaTypeLabel(type: string): string {
	if (type.includes('a2a')) return 'A2A';
	if (type.includes('mcp')) return 'MCP';
	if (type.includes('agent-skills')) return 'SKILL';
	return type.split('/').pop()?.split('+')[0] || type;
}

/** The entry types to badge, one per label, in first-seen order. */
export function extractEntryTypes(aicard: CatalogEntry): string[] {
	const entries = aicard.data?.entries || [];
	if (entries.length > 0) {
		const labels = new Set<string>();
		return entries
			.map((e) => e.type || '')
			.filter((type) => {
				const label = mediaTypeLabel(type);
				if (labels.has(label)) return false;
				labels.add(label);
				return true;
			});
	}
	// A catalog that links its entries instead of embedding them shows its own type.
	return aicard.type ? [aicard.type] : [];
}

export function extractShortTag(tag: string): string {
	if (tag.startsWith('oasf:')) {
		const segment = tag.split('/').pop() || '';
		return segment
			.split('_')
			.map((w) => w.charAt(0).toUpperCase() + w.slice(1))
			.join(' ');
	}
	const parts = tag.split(':');
	return (parts[parts.length - 1] || '').replace(/_/g, ' ');
}

export function getTrustStatus(aicard: CatalogEntry): TrustStatus | null {
	const status = aicard.extensions?.[TRUST_STATUS_METADATA_KEY] as TrustStatus | undefined;
	if (!status || typeof status.trusted !== 'boolean' || typeof status.verified !== 'boolean') {
		return null;
	}

	return status;
}

export function getUsageMetrics(aicard: CatalogEntry): UsageMetrics | null {
	const m = aicard.extensions?.['org.agntcy.dir.usage.v1.Metrics'] as UsageMetrics | undefined;
	if (!m || typeof m.pullCount !== 'number') return null;
	return m;
}

export function formatDownloads(n: number): string {
	if (n >= 1000) return (n / 1000).toFixed(1).replace(/\.0$/, '') + 'k';
	return n.toString();
}

/** The record CID in urn:air:<publisher>:org.agntcy/ref/<cid>[:<kind>], or '' for any other identifier. */
export function extractCid(identifier: string): string {
	return /^urn:air:[^:]+:org\.agntcy\/ref\/([^:]+)/.exec(identifier || '')?.[1] ?? '';
}

export function exportFormatForType(type: string): ExportFormat {
	if (type.includes('a2a')) return { format: 'a2a', label: 'Download', ext: 'json' };
	if (type.includes('mcp'))
		return { format: 'mcp-ghcopilot', label: 'Download', ext: 'json' };
	if (type.includes('agent-skills') && type.endsWith('+md'))
		return { format: 'agent-skill', label: 'Download', ext: 'md' };
	if (type.includes('agent-skills') && type.endsWith('+gzip'))
		return { format: 'agent-skill', label: 'Download', ext: 'gzip' };
	return { format: 'oasf', label: 'Download', ext: 'json' };
}

/** The document an entry links, else its record's export in the entry's format; '' when it names no record here. */
export function entryDownloadHref(entry: { identifier?: string; type?: string; url?: string }): string {
	if (entry.url) return entry.url;
	const cid = extractCid(entry.identifier || '');
	return cid ? `/v1/agents/${encodeURIComponent(cid)}/export?format=${exportFormatForType(entry.type || '').format}` : '';
}

/** A fetched entry document as shown: pretty-printed when it is JSON, with the entries it lists. */
export function readEntryDocument(text: string): { text: string; entries: SubEntry[] } {
	try {
		const doc = JSON.parse(text);
		return { text: JSON.stringify(doc, null, 2), entries: Array.isArray(doc?.entries) ? doc.entries : [] };
	} catch {
		return { text, entries: [] };
	}
}

export function extractEntryName(entry: SubEntry): string {
	const mt = entry.type || '';
	const data = entry.data as Record<string, unknown> | undefined;
	if (mt.includes('a2a')) {
		const card = data?.card_data as Record<string, unknown> | undefined;
		return (card?.name as string) || entry.displayName || entry.identifier || 'Unnamed';
	}
	if (mt.includes('mcp')) return (data?.name as string) || entry.displayName || entry.identifier || 'Unnamed';
	return entry.displayName || entry.identifier || 'Unnamed';
}

export function extractEntryVersion(entry: SubEntry): string {
	const mt = entry.type || '';
	const data = entry.data as Record<string, unknown> | undefined;
	if (mt.includes('a2a')) {
		const card = data?.card_data as Record<string, unknown> | undefined;
		return (card?.version as string) || entry.version || '-';
	}
	return entry.version || '-';
}
