// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { extractEntryTypes, getEntryScanManifest, mediaTypeLabel } from './utils';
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
});
