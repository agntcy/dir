// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

import { afterEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen } from '@testing-library/svelte';
import DetailModal from './DetailModal.svelte';
import type { CatalogEntry } from '#lib/types.ts';

const ref = 'urn:air:localhost:org.agntcy/ref/bafyrei123';

describe('DetailModal', () => {
	afterEach(() => {
		cleanup();
		vi.unstubAllGlobals();
	});

	it('shows the document an entry links, with its digest', async () => {
		vi.stubGlobal('fetch', () => Promise.resolve(new Response('{"name":"Weather"}')));
		const aicard: CatalogEntry = {
			identifier: `${ref}:a2a`,
			displayName: 'Weather',
			type: 'application/a2a-agent-card+json',
			url: '/v1/agents/bafyrei123/export?format=a2a',
			digest: 'sha256:abc'
		};

		render(DetailModal, { aicard, onclose: () => {} });

		// The document opens on View, for A2A cards and MCP documents.
		expect(screen.queryByText(/"name": "Weather"/)).toBeNull();
		await fireEvent.click(screen.getByText('View'));
		expect(await screen.findByText(/"name": "Weather"/)).toBeTruthy();
		expect(screen.getByText('sha256:abc')).toBeTruthy();
		expect(screen.getByText('A2A', { selector: 'dd' })).toBeTruthy();
		expect(screen.getByText('Download').closest('a')?.getAttribute('href')).toBe(aicard.url);
	});

	it('lists the entries of a linked nested catalog', async () => {
		const nested = {
			specVersion: '1.0',
			entries: [
				{ identifier: `${ref}:mcp`, displayName: 'Weather - MCP', type: 'application/mcp-server+json', url: 'https://dir.example.com/v1/agents/bafyrei123/export?format=mcp' }
			]
		};
		vi.stubGlobal('fetch', () => Promise.resolve(new Response(JSON.stringify(nested))));
		const aicard: CatalogEntry = {
			identifier: ref,
			displayName: 'Weather',
			type: 'application/ai-catalog+json',
			url: '/v1/agents/bafyrei123/export?format=ai-catalog'
		};

		render(DetailModal, { aicard, onclose: () => {} });

		expect(await screen.findByText('Weather - MCP')).toBeTruthy();
		// The catalog downloads from this Directory's export, which is not shown as a source.
		const downloads = screen.getAllByText('Download').map((a) => a.closest('a')?.getAttribute('href'));
		expect(downloads).toEqual([aicard.url, nested.entries[0].url]);
		expect(screen.queryByText('Source')).toBeNull();
	});

	it('shows a skill by its link and digest', async () => {
		vi.stubGlobal('fetch', () => Promise.reject(new TypeError('Failed to fetch')));
		const url = 'https://publisher.example/skill/SKILL.md';
		const aicard: CatalogEntry = {
			identifier: `${ref}:skill`,
			displayName: 'Weather',
			type: 'application/agent-skills+md',
			url,
			digest: 'sha256:def'
		};

		render(DetailModal, { aicard, onclose: () => {} });

		// A skill is not viewed: its link and digest are shown.
		expect(screen.queryByText('View')).toBeNull();
		expect(screen.getByText(url).getAttribute('href')).toBe(url);
		expect(screen.getByText('sha256:def')).toBeTruthy();
	});

	it('opens a catalog entry from its row, with its scan', async () => {
		const nested = {
			specVersion: '1.0',
			entries: [{ identifier: 'urn:air:acme.example:weather:mcp', displayName: 'Weather', type: 'application/mcp-server-card+json', url: 'https://acme.example/weather.json', digest: 'sha256:aa' }]
		};
		vi.stubGlobal('fetch', () => Promise.resolve(new Response(JSON.stringify(nested))));
		const scan = { scannerType: 'MCP', isSafe: false, maxSeverity: 'HIGH', entries: [{ identifier: 'urn:air:acme.example:weather:mcp', digest: 'sha256:aa', isSafe: false, maxSeverity: 'HIGH', status: 'completed' as const }] };
		const aicard: CatalogEntry = {
			identifier: `${ref}:catalog`,
			displayName: 'Acme',
			type: 'application/ai-catalog+json',
			url: 'https://acme.example/.well-known/ai-catalog.json',
			extensions: { 'org.agntcy.dir.security.v1.ScanResult': { isSafe: false, maxSeverity: 'HIGH', reports: [scan] } }
		};
		const opened: CatalogEntry[] = [];

		render(DetailModal, { aicard, onclose: () => {}, onopen: (e: CatalogEntry) => opened.push(e) });

		// By the Scans title: the verdict, its severity, how many entries are unsafe and the findings.
		expect(await screen.findByText('1 of 1 entries unsafe · 0 findings')).toBeTruthy();
		expect(screen.getByText('Unsafe')).toBeTruthy();
		expect(screen.getByText('High')).toBeTruthy();
		await fireEvent.click(await screen.findByText('Weather'));
		expect(opened[0].identifier).toBe('urn:air:acme.example:weather:mcp');
		expect((opened[0].extensions?.['org.agntcy.dir.security.v1.ScanResult'] as { isSafe: boolean }).isSafe).toBe(false);
	});

	it('views and downloads the data an entry embeds; says it is not signed or scanned', async () => {
		vi.stubGlobal('fetch', () => Promise.reject(new TypeError('Failed to fetch')));
		const aicard = {
			identifier: 'urn:air:acme.example:weather:mcp',
			displayName: 'Weather',
			type: 'application/mcp-server-card+json',
			data: { name: 'io.example/weather' }
		} as unknown as CatalogEntry;

		render(DetailModal, { aicard, onclose: () => {} });

		expect(screen.getByText('Download').closest('a')?.getAttribute('href')).toMatch(/^data:application\/json/);
		// The data shows on View.
		const shownData = /^\{\s*"name": "io.example\/weather"\s*\}$/;
		expect(screen.queryByText(shownData)).toBeNull();
		await fireEvent.click(screen.getByText('View'));
		expect(await screen.findByText(shownData)).toBeTruthy();
		expect(screen.getByText('Not verified')).toBeTruthy();
		expect(screen.getByText('Not scanned')).toBeTruthy();
	});

	it('opens a sub-catalog with the catalog\'s scans, which hold its entries\' verdicts', async () => {
		const nested = {
			specVersion: '1.0',
			entries: [{ identifier: 'urn:air:acme.example:tools:catalog', displayName: 'Tools', type: 'application/ai-catalog+json', url: 'https://acme.example/tools.json', digest: 'sha256:tt' }]
		};
		vi.stubGlobal('fetch', () => Promise.resolve(new Response(JSON.stringify(nested))));
		const manifest = { isSafe: false, maxSeverity: 'HIGH', reports: [{ scannerType: 'MCP', isSafe: false, maxSeverity: 'HIGH', entries: [
			{ identifier: 'urn:air:acme.example:tools:catalog', digest: 'sha256:tt', isSafe: false, maxSeverity: 'HIGH', status: 'completed' as const, findingCount: 2 },
			{ identifier: 'urn:air:acme.example:clock:mcp', isSafe: false, maxSeverity: 'HIGH', status: 'completed' as const, findingCount: 2 }
		] }] };
		const opened: CatalogEntry[] = [];

		render(DetailModal, {
			aicard: { identifier: `${ref}:catalog`, displayName: 'Acme', type: 'application/ai-catalog+json', url: 'https://acme.example/.well-known/ai-catalog.json',
				extensions: { 'org.agntcy.dir.security.v1.ScanResult': manifest } },
			onclose: () => {},
			onopen: (e: CatalogEntry) => opened.push(e)
		});

		await fireEvent.click(await screen.findByText('Tools'));
		expect(opened[0].extensions?.['org.agntcy.dir.security.v1.ScanResult']).toEqual(manifest);
	});

	it('goes back to the catalog an entry was opened from', async () => {
		vi.stubGlobal('fetch', () => Promise.reject(new TypeError('Failed to fetch')));
		let back = 0;

		render(DetailModal, {
			aicard: { identifier: 'urn:air:acme.example:weather:mcp', displayName: 'Weather', type: 'application/mcp-server-card+json' },
			onclose: () => {},
			back: { name: 'Acme', go: () => back++ }
		});

		await fireEvent.click(screen.getByText('Acme'));
		expect(back).toBe(1);
	});

	it('lists each record signature this Directory verified, by its signer', async () => {
		vi.stubGlobal('fetch', () => Promise.reject(new TypeError('Failed to fetch')));
		const key = 'did:key:zDnaerDaTF5BXEavCrfRZEk316dpbLsfPDZ3WJ5hRTPFU2169';
		const aicard: CatalogEntry = {
			identifier: `${ref}:a2a`,
			displayName: 'Weather',
			type: 'application/a2a-agent-card+json',
			trustManifests: [
				{
					contributor: 'https://dir.example.com',
					attestations: [{ type: 'record-signature', uri: 'https://dir.example.com/v1/agents/bafyrei123/signatures/sha256:aa', digest: 'sha256:aa', size: 2048 }],
					extensions: { 'org.agntcy.dir.security.v1.Signer': { identity: key } }
				},
				{
					contributor: 'https://dir.example.com',
					attestations: [{ type: 'record-signature', uri: 'https://dir.example.com/v1/agents/bafyrei123/signatures/sha256:bb', digest: 'sha256:bb' }],
					extensions: { 'org.agntcy.dir.security.v1.Signer': { identity: 'mailto:alice@example.com', issuer: 'https://accounts.google.com' } }
				}
			]
		};

		render(DetailModal, { aicard, onclose: () => {} });

		// By the title: verified, and by whom; each signature below.
		expect(screen.getByText('Verified')).toBeTruthy();
		expect(screen.getByText('1 key · 1 keyless')).toBeTruthy();
		expect(screen.getByText('did:key:zDnaerD…FU2169').getAttribute('title')).toBe(key);
		expect(screen.getByText('alice@example.com')).toBeTruthy();
		expect(screen.getByText('https://accounts.google.com')).toBeTruthy();
		const link = screen.getByTitle('sha256:aa');
		expect(link.textContent?.replace(/\s+/g, ' ')).toBe('Signature · 2.0 KB');
		expect(link.getAttribute('href')).toBe(aicard.trustManifests?.[0].attestations?.[0].uri);
	});

});
