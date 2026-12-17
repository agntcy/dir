// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import {
	entryDownloadHref,
	exportFormatForType,
	extractCid,
	extractEntryName,
	extractEntryTypes,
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

describe('extractCid', () => {
	it('reads the CID of a Directory entry identifier, with or without its kind', () => {
		expect(extractCid('urn:air:dir.example.com:org.agntcy/ref/bafyrei123:a2a')).toBe('bafyrei123');
		expect(extractCid('urn:air:localhost:org.agntcy/ref/bafyrei123')).toBe('bafyrei123');
	});

	it('returns nothing for other identifiers', () => {
		expect(extractCid('urn:air:org.agntcy:cid:bafyrei123')).toBe('');
		expect(extractCid('urn:air:dir.example.com:org.agntcy/catalog:mcp')).toBe('');
		expect(extractCid('urn:air:publisher.example:weather-agent')).toBe('');
		expect(extractCid('')).toBe('');
	});
});

describe('entryDownloadHref', () => {
	const identifier = 'urn:air:localhost:org.agntcy/ref/bafyrei123:skill';

	it('downloads the document an entry links', () => {
		const url = 'https://dir.example.com/v1/agents/bafyrei123/export?format=agent-skill';

		expect(entryDownloadHref({ identifier, type: 'application/agent-skills+gzip', url })).toBe(url);
	});

	it('exports the record of an entry that embeds its data, skill bundles as agent-skill', () => {
		expect(entryDownloadHref({ identifier, type: 'application/agent-skills+gzip' })).toBe(
			'/v1/agents/bafyrei123/export?format=agent-skill'
		);
		expect(exportFormatForType('application/agent-skills+gzip')).toEqual({ format: 'agent-skill', label: 'Download', ext: 'gzip' });
	});

	it('has nothing to download for an entry of another publisher without a url', () => {
		expect(entryDownloadHref({ identifier: 'urn:air:publisher.example:weather-agent', type: 'application/a2a-agent-card+json' })).toBe('');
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
