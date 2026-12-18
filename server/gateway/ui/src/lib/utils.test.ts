// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import {
	extractEntryVersion,
	shorten,
	isOwnUrl,
	entryDownloadHref,
	exportFormatForType,
	extractEntryName,
	extractEntryTypes,
	getCatalogEntryScan,
	getEntryScanManifest,
	mediaTypeLabel,
	readEntryDocument
} from './utils';
import type { CatalogEntry } from './types';

const key = 'org.agntcy.dir.security.v1.ScanResult';

describe('getEntryScanManifest', () => {
	it('returns the manifest the registry set on an entry', () => {
		const manifest = {
			status: 'partial',
			isSafe: true,
			maxSeverity: 'LOW',
			findingCount: 1,
			reports: [{ scannerType: 'MCP', status: 'partial', isSafe: true, maxSeverity: 'LOW' }]
		};

		expect(getEntryScanManifest({ type: 'application/mcp-server-card+json', extensions: { [key]: manifest } })).toEqual(manifest);
	});

	it('treats an entry without a manifest as not scanned', () => {
		expect(getEntryScanManifest({ type: 'application/a2a-agent-card+json' })).toBeNull();
		expect(getEntryScanManifest({ extensions: { 'com.example.other': true } })).toBeNull();
	});

	it('ignores a manifest with no reports', () => {
		expect(getEntryScanManifest({ extensions: { [key]: { isSafe: true, maxSeverity: 'NONE', reports: [] } } })).toBeNull();
	});
});

describe('extractEntryTypes', () => {
	const catalog = (...types: string[]) =>
		({ type: 'application/ai-catalog+json', data: { entries: types.map((type) => ({ type })) } }) as unknown as CatalogEntry;

	it('keeps one type per badge label, in first-seen order', () => {
		const types = extractEntryTypes(
			catalog('text/markdown', 'text/markdown', 'text/plain', 'application/ai-skill', 'application/ai-skill', 'text/markdown')
		);

		expect(types).toEqual(['text/markdown', 'text/plain', 'application/ai-skill']);
	});

	it('merges different types that show the same label', () => {
		const types = extractEntryTypes(
			catalog('application/mcp-server-card+json', 'application/mcp-server+json', 'application/agent-skills+md', 'text/markdown; profile="urn:air:agent-skills"')
		);

		expect(types.map(mediaTypeLabel)).toEqual(['MCP', 'SKILL']);
	});

	it('shows the type of a catalog that links its entries', () => {
		const linked = { type: 'application/ai-catalog+json', url: '/v1/agents/bafy/export?format=ai-catalog' } as CatalogEntry;

		expect(extractEntryTypes(linked)).toEqual(['application/ai-catalog+json']);
	});
});

describe('entryDownloadHref', () => {
	it('downloads the document an entry links', () => {
		const url = 'https://dir.example.com/v1/agents/bafyrei123/export?format=agent-skill';

		expect(entryDownloadHref({ url })).toBe(url);
	});

	it('downloads the data an entry embeds', () => {
		const href = entryDownloadHref({ data: { name: 'io.example/weather' } });

		expect(href.startsWith('data:application/json;charset=utf-8,')).toBe(true);
		expect(JSON.parse(decodeURIComponent(href.split(',')[1]))).toEqual({ name: 'io.example/weather' });
		expect(entryDownloadHref({})).toBe('');
	});

	it('has nothing to download for an entry that embeds its data', () => {
		expect(entryDownloadHref({})).toBe('');
	});

	it('names a skill bundle download .gzip', () => {
		expect(exportFormatForType('application/agent-skills+gzip')).toEqual({ format: 'agent-skill', label: 'Download', ext: 'gzip' });
	});
});

describe('extractEntryName', () => {
	it('names an entry that links its document by its display name', () => {
		const entry = { type: 'application/mcp-server+json', displayName: 'Weather - MCP', url: '/v1/agents/bafy/export?format=mcp' };

		expect(extractEntryName(entry)).toBe('Weather - MCP');
	});
});

describe('readEntryDocument', () => {
	it('pretty-prints a JSON document and lists the entries of a catalog', () => {
		const doc = readEntryDocument('{"specVersion":"1.0","entries":[{"identifier":"urn:air:localhost:org.agntcy/ref/bafy:a2a"}]}');

		expect(doc.text).toBe(JSON.stringify({ specVersion: '1.0', entries: [{ identifier: 'urn:air:localhost:org.agntcy/ref/bafy:a2a' }] }, null, 2));
		expect(doc.entries).toEqual([{ identifier: 'urn:air:localhost:org.agntcy/ref/bafy:a2a' }]);
	});

	it('keeps any other document as it is', () => {
		expect(readEntryDocument('---\nname: weather\n---\n')).toEqual({ text: '---\nname: weather\n---\n', entries: [] });
	});
});

describe('getCatalogEntryScan', () => {
	const record = {
		isSafe: false,
		maxSeverity: 'HIGH',
		reports: [
			{
				scannerType: 'MCP', isSafe: false, maxSeverity: 'HIGH', updatedAt: '2026-12-17T00:00:00Z',
				findings: [{ severity: 'HIGH', message: 'poisoned tool', location: 'urn:a' }, { severity: 'LOW', message: 'no timeout', location: 'urn:b' }],
				entries: [
					{ identifier: 'urn:a', version: '1.0', digest: 'sha256:aa', isSafe: false, maxSeverity: 'HIGH', status: 'completed' as const },
					{ identifier: 'urn:b', isSafe: true, maxSeverity: 'LOW', status: 'completed' as const }
				]
			},
			{ scannerType: 'SKILL', isSafe: true, maxSeverity: 'INFO' }
		]
	};

	it('takes the verdict and findings of the matching entry', () => {
		const scan = getCatalogEntryScan(record, { identifier: 'urn:a', version: '1.0', digest: 'sha256:aa' })!;
		expect(scan.isSafe).toBe(false);
		expect(scan.reports).toHaveLength(1);
		expect(scan.reports[0].findings).toEqual([{ severity: 'HIGH', message: 'poisoned tool', location: 'urn:a' }]);
	});

	it('does not match another version or digest', () => {
		expect(getCatalogEntryScan(record, { identifier: 'urn:a', version: '2.0' })).toBeNull();
		expect(getCatalogEntryScan(record, { identifier: 'urn:a', digest: 'sha256:bb' })).toBeNull();
		expect(getCatalogEntryScan(record, { identifier: 'urn:zzz' })).toBeNull();
	});

	it("gives one of the record's own artifacts its scanner's report", () => {
		const scan = getCatalogEntryScan(record, { identifier: 'urn:own:skill', type: 'application/agent-skills+md' }, true)!;
		expect(scan.reports).toEqual([record.reports[1]]);
		expect(getCatalogEntryScan(record, { identifier: 'urn:own:skill', type: 'application/agent-skills+md' })).toBeNull();
	});

	it("prefers the entry's own ScanResult", () => {
		const own = { isSafe: true, maxSeverity: 'NONE', reports: [{ scannerType: 'A2A', isSafe: true, maxSeverity: 'NONE' }] };
		expect(getCatalogEntryScan(record, { identifier: 'urn:a', extensions: { 'org.agntcy.dir.security.v1.ScanResult': own } })).toEqual(own);
	});
});

describe('shorten', () => {
	it('keeps both ends of a long identifier', () => {
		expect(shorten('sha256:3d0097cb4f969805619bd5c321ab66af47fb85b2ed807c28e03ec8fb2557b9d9')).toBe('sha256:3d0097cb…57b9d9');
		expect(shorten('did:key:zDnaerDaTF5BXEavCrfRZEk316dpbLsfPDZ3WJ5hRTPFU2169')).toBe('did:key:zDnaerD…FU2169');
		expect(shorten('sha256:abc')).toBe('sha256:abc');
	});
});

describe('isOwnUrl', () => {
	it('tells this Directory\'s URLs from another host\'s', () => {
		expect(isOwnUrl('/v1/agents/bafy/export?format=ai-catalog')).toBe(true);
		expect(isOwnUrl(`${location.origin}/v1/agents/bafy/export`)).toBe(true);
		expect(isOwnUrl('https://acme.example/.well-known/ai-catalog.json')).toBe(false);
	});
});

describe('extractEntryVersion', () => {
	it('takes the version the catalog lists, else the one its embedded document gives', () => {
		expect(extractEntryVersion({ version: '2.0.0', data: { version: '1.0.0' } })).toBe('2.0.0');
		expect(extractEntryVersion({ data: { name: 'io.example/weather', version: '1.0.0' } })).toBe('1.0.0');
		expect(extractEntryVersion({ data: { card_data: { version: '0.3.0' } } })).toBe('0.3.0');
		expect(extractEntryVersion({ url: 'https://acme.example/SKILL.md' })).toBe('-');
	});
});
