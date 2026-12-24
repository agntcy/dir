import type { CatalogEntry, ScanManifest, ScanReportSummary, SubEntry, ExportFormat, UsageMetrics, TrustStatus } from './types';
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

const SEVERITIES = ['NONE', 'INFO', 'LOW', 'MEDIUM', 'HIGH', 'CRITICAL'];

/** The highest of severities, NONE when there are none. */
export function highestSeverity(severities: string[]): string {
	return severities.reduce((a, b) => (SEVERITIES.indexOf(b) > SEVERITIES.indexOf(a) ? b : a), 'NONE');
}

/**
 * The scan of one entry of a catalog: its own ScanResult, else the catalog's
 * reports[].entries that match it by identifier, version and digest (each
 * compared when both sides set it), with the findings that name it. An entry
 * of the record itself (ownArtifact) takes its scanner's report.
 */
export function getCatalogEntryScan(record: ScanManifest | null, entry: SubEntry, ownArtifact = false): ScanManifest | null {
	const own = readScanManifest(entry.extensions);
	if (own) return own;
	if (!record || !entry.identifier) return null;
	const same = (a?: string, b?: string) => !a || !b || a === b;
	const reports: ScanReportSummary[] = [];
	for (const r of record.reports) {
		const e = r.entries?.find((x) => x.identifier === entry.identifier && same(x.version, entry.version) && same(x.digest, entry.digest));
		if (e) {
			const findings = r.findings?.filter((f) => f.location === entry.identifier);
			reports.push({ scannerType: r.scannerType, isSafe: e.isSafe, maxSeverity: e.maxSeverity, status: e.status, findingCount: e.findingCount, updatedAt: r.updatedAt, findings });
		} else if (ownArtifact && r.scannerType.toUpperCase() === mediaTypeLabel(entry.type || '')) {
			reports.push(r);
		}
	}
	if (reports.length === 0) return null;
	return {
		reports,
		isSafe: reports.every((r) => r.isSafe),
		maxSeverity: highestSeverity(reports.map((r) => r.maxSeverity)),
		status: new Set(reports.map((r) => r.status)).size === 1 ? reports[0].status : 'partial'
	};
}

export function hasScanManifest(aicard: CatalogEntry): boolean {
	return getScanManifest(aicard) !== null;
}

/** The short name a media type's badge shows, such as "MCP" or "markdown". */
export function mediaTypeLabel(type: string): string {
	if (type.includes('a2a')) return 'A2A';
	if (type.includes('mcp')) return 'MCP';
	if (type.includes('agent-skills')) return 'SKILL';
	if (type.includes('ai-catalog')) return 'AI Catalog';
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

/** Where an entry downloads from: the document it links, or the data it embeds as a data: URL. */
export function entryDownloadHref(entry: { url?: string; data?: unknown }): string {
	if (entry.url) return entry.url;
	if (entry.data === undefined || entry.data === null) return '';
	const text = typeof entry.data === 'string' ? entry.data : JSON.stringify(entry.data, null, 2);
	return `data:${typeof entry.data === 'string' ? 'text/plain' : 'application/json'};charset=utf-8,${encodeURIComponent(text)}`;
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

/** An entry's version: as its catalog lists it, else as the document it embeds gives it. */
export function extractEntryVersion(entry: SubEntry): string {
	const data = entry.data as Record<string, unknown> | undefined;
	const card = data?.card_data as Record<string, unknown> | undefined;
	const embedded = typeof data?.version === 'string' ? data.version : typeof card?.version === 'string' ? card.version : '';
	return entry.version || embedded || '-';
}

/** The artifact's size in bytes, as GET /v1/agents/{id} gives it, or null. */
export function artifactSize(entry: { extensions?: Record<string, unknown> }): number | null {
	const size = (entry.extensions?.['org.agntcy.dir.core.v1.Artifact'] as { size?: number } | undefined)?.size;
	return typeof size === 'number' ? size : null;
}

/** A byte count as a reader takes it in: 512 B, 3.4 KB, 1.2 MB. */
export function formatBytes(n: number): string {
	if (n < 1024) return `${n} B`;
	if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KB`;
	return `${(n / 1024 / 1024).toFixed(1)} MB`;
}

/** A long identifier short enough to read at a glance: did:key:zDnaerD…U2169, sha256:3d0097cb…57b9d9. */
export function shorten(id: string): string {
	return id.length > 28 ? `${id.slice(0, 15)}…${id.slice(-6)}` : id;
}

/** Whether a URL is this Directory's own, such as an export: one a reader need not be shown. */
export function isOwnUrl(url: string): boolean {
	return typeof location !== 'undefined' && (url.startsWith('/') || url.startsWith(location.origin + '/'));
}

/** Whether the view can show the entry's document: A2A cards and MCP server documents are JSON. */
export function isViewable(type: string): boolean {
	return type.includes('a2a') || type.includes('mcp');
}
