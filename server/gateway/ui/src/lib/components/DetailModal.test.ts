// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

import { afterEach, describe, expect, it, vi } from 'vitest';
import { cleanup, render, screen } from '@testing-library/svelte';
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

		expect(await screen.findByText(/"name": "Weather"/)).toBeTruthy();
		expect(screen.getByText('sha256:abc')).toBeTruthy();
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
		expect(screen.getByText('Download').closest('a')?.getAttribute('href')).toBe(nested.entries[0].url);
	});

	it('falls back to the link and digest when the document cannot be fetched', async () => {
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

		expect(await screen.findByText('Could not load the document: Failed to fetch')).toBeTruthy();
		expect(screen.getByText(url).getAttribute('href')).toBe(url);
		expect(screen.getByText('sha256:def')).toBeTruthy();
	});
});
