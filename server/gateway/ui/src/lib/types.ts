export interface AICardFilterCriteria {
	searchQuery: string;
	mediaTypes: Set<string>;
	statusFilters: Set<string>; // 'trusted'
	activeTags: Set<string>;
	scanSafe: boolean; // true = show only records where all scanners report safe
}

/** completed: every scan ran. partial: some ran. failed: none reached a verdict. */
export type ScanStatus = 'completed' | 'partial' | 'failed';

export interface ScanReportSummary {
	scannerType: string;
	isSafe: boolean;
	maxSeverity: string;
	updatedAt?: string;
	/** Set on the manifests of AI Catalog entries. */
	status?: ScanStatus;
	findingCount?: number;
	/** Set only by GET /v1/agents/{id}: the report's top findings, highest severity first. */
	findings?: ScanFinding[];
	/** Set only by GET /v1/agents/{id} for a scanned AI Catalog: the verdict on each of its entries. */
	entries?: { identifier: string; version?: string; digest?: string; status?: ScanStatus; isSafe: boolean; maxSeverity: string; findingCount?: number }[];
}

export interface ScanFinding {
	severity: string;
	message: string;
	/** The identifier of the catalog entry the finding came from. */
	location?: string;
}

export interface ScanManifest {
	isSafe: boolean;
	maxSeverity: string;
	reports: ScanReportSummary[];
	/** Set on the manifests of AI Catalog entries; a record's manifest only holds verdicts. */
	status?: ScanStatus;
	findingCount?: number;
}

export interface UsageMetrics {
	pullCount: number;
	lookupCount: number;
	providerCount: number;
}

export interface TrustStatus {
	trusted: boolean;
	verified: boolean;
}

export const TRUST_STATUS_METADATA_KEY = 'org.agntcy.dir.trust.v1.Status';

export interface CatalogTag {
	id: string;
	label: string;
}

/** One OASF class the extractor matched, with the score and tier that ranked it. */
export interface ScoredClass {
	id: number;
	/** Hierarchical OASF name, e.g. "natural_language_processing/text_classification". */
	name: string;
	/** Combined relevance score in [0,1]; higher is closer. */
	score: number;
	/** 1-based score group; tier 1 is the closest cluster of matches. */
	tier: number;
}

/**
 * Response of POST /v1/extract. Lists are absent rather than empty when the
 * extractor matched nothing, since protojson omits empty repeated fields.
 */
export interface ExtractTaxonomyResponse {
	skills?: ScoredClass[];
	domains?: ScoredClass[];
	/**
	 * Salient terms lifted from the text. They have no OASF class behind them and
	 * therefore no catalog tag, so tag-oriented consumers must ignore them.
	 */
	keywords?: string[];
}

/**
 * An extracted OASF class that some record in this registry actually carries,
 * i.e. one that survived the intersect against /v1/tags.
 */
export interface SuggestedTag {
	/** Catalog tag id, ready to hand to the same filter path as any other tag. */
	id: string;
	/** Display label, taken from the catalog tag so it reads like the rest of the list. */
	label: string;
	/** Full hierarchical OASF name, which the leaf-only label drops. */
	name: string;
	kind: 'skill' | 'domain';
	score: number;
}

export interface CatalogEntry {
	identifier: string;
	displayName: string;
	type: string;
	/** Set instead of data when the entry links its document; digest is then the document's. */
	url?: string;
	digest?: string;
	data?: EntryData;
	version?: string;
	description?: string;
	tags?: string[];
	updatedAt?: string;
	trustManifests?: TrustManifest[];
	extensions?: Record<string, unknown>;
}

export interface EntryData {
	entries?: SubEntry[];
	skillManifest?: SkillManifest;
	specVersion?: string;
}

export interface SubEntry {
	identifier?: string;
	displayName?: string;
	type?: string;
	url?: string;
	digest?: string;
	version?: string;
	data?: Record<string, unknown>;
	extensions?: Record<string, unknown>;
}

export interface SkillManifest {
	name?: string;
	version?: string;
	description?: string;
}

/** A Trust Manifest: who vouches for the entry, with what evidence. */
/** This Directory's attestation of the record signatures one signer made, as GET /v1/agents serves it. */
export interface TrustManifest {
	contributor?: string;
	/** Record signatures this Directory verified, each by URL and digest. */
	attestations?: { type?: string; uri?: string; digest?: string; size?: number }[];
	/** extensions['org.agntcy.dir.security.v1.Signer'] names the signer. */
	extensions?: Record<string, Signer | undefined>;
}

/** A record signer: a key as its did:key, or a keyless signer's OIDC subject (a URI or mailto:) and issuer. */
export interface Signer {
	identity?: string;
	issuer?: string;
}

export interface ExportFormat {
	format: string;
	label: string;
	ext: string;
}
