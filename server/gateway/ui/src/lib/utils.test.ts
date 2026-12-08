// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { getEntryScanManifest } from './utils';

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
