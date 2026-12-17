---
icon: material/book-open-variant
---

# AI Catalog

Directory stores agents, MCP servers, Agent Skills and AI Catalogs as OASF records, and serves them as an [AI Catalog](https://github.com/agntcy/ai-catalog). Since OASF 1.2.0, each module carries its payload, such as an A2A Agent Card, an MCP `server.json`, a `SKILL.md` or an AI Catalog document, in its `artifact`. The payload is either **embedded** in the record or **linked** by URL.

## Embedded and linked artifacts

A module artifact is a descriptor of the payload:

| Field | Embedded | Linked |
|-------|----------|--------|
| `media_type` | The payload's type, such as `application/a2a-agent-card+json` | Same |
| `digest` | `sha256:…`, `sha384:…` or `sha512:…` of the payload bytes | Same |
| `size` | Size of the payload in bytes | Required |
| `data` or `json` | The bytes (base64), or a JSON object | - |
| `urls` | Optional mirrors | Where the payload is served, `http` or `https` |

```json
{
  "name": "integration/a2a",
  "data": { "url": "https://agent.example.com/a2a", "supported_protocols": ["JSONRPC"] },
  "artifact": {
    "media_type": "application/a2a-agent-card+json",
    "digest": "sha256:69e58009…",
    "size": 298,
    "urls": ["https://agent.example.com/.well-known/agent-card.json"]
  }
}
```

On push and sync, Directory refuses a record whose artifact:

- has no payload;
- has an invalid digest;
- has a URL that is not absolute `http` or `https`;
- embeds bytes that do not match the digest and size;
- or is only linked and declares no size.

Set `ingest.https_only` on the server, and `indexer.https_only` on the reconciler, to accept `https` URLs only.

Directory does not fetch linked payloads when it stores a record. The clients that read them do, and they check the bytes against the digest and size.

## Import and export

`dirctl import` writes OASF 1.2.0 records with the payload embedded, and the digest of the bytes as published:

```bash
dirctl import --type=a2a --file-path=./agent-card.json
dirctl import --type=mcp --file-path=./server.json
dirctl import --type=agent-skill --file-path=./my-skill      # or ./SKILL.md, or ./skill.gzip
dirctl import --type=ai-catalog --file-path=./ai-catalog.json
```

An imported AI Catalog becomes one record that stores the document unchanged, signatures included.

`dirctl export` writes a stored payload back byte for byte, so it matches its digest:

| Format | Writes |
|--------|--------|
| `a2a` | The Agent Card |
| `mcp` | The MCP `server.json` |
| `agent-skill` | The `SKILL.md`, or the skill bundle (`.gzip`) when that is what the record stores |
| `ai-catalog` | The AI Catalog document |

When a record only links the payload, `dirctl export` and `dirctl install` fetch it over `https` and check it against the digest and size first. Two flags change that:

- `--allow-http` also allows plain `http`, and private or local addresses, for example a local file server;
- `--max-artifact-size` bounds the payload, in bytes (default 512 MiB).

## Directory as an AI Catalog

The HTTP gateway serves the Directory's records as AI Catalog entries. Set `http_gateway.public_url` to the address clients reach it at: entry identifiers and links are built from it.

| Endpoint | Serves |
|----------|--------|
| `/.well-known/ai-catalog.json` | Four sub-catalogs: A2A Agents, MCP Servers (`server.json` and Server Cards), Agent Skills (`SKILL.md` and bundles), and AI Catalogs |
| `/v1/catalog?filter=…` | An AI Catalog of the entries that match the filter |
| `/v1/agents`, `/v1/agents/<cid>` | The same entries as the Directory API returns them |
| `/v1/agents/<cid>/export?format=…` | A record's payload, in one of the formats above |

Each module with an artifact becomes one entry:

- **Identifier:** `urn:air:<public_url host>:org.agntcy/ref/<cid>:<kind>`, where kind is `a2a`, `mcp`, `skill` or `catalog`.
- **`url`:** the record's export in the module's format for an embedded artifact, or the artifact's own URL for a linked one.
- **`digest`:** the artifact's digest, so a client verifies what it downloads.
- **`type`:** the artifact's media type.

A record with several artifacts becomes one entry, `urn:air:<host>:org.agntcy/ref/<cid>`, for its nested catalog. Listings link that nested catalog at the record's `ai-catalog` export. The record's own entry, `/v1/agents/<cid>`, embeds it.

### Filters

The filter of `/v1/catalog` and `/v1/agents` takes `field=value` clauses joined by `AND`, with comma-separated values for OR:

| Field | Matches |
|-------|---------|
| `identifier` | The record a Directory entry identifier names |
| `digest` | Records with a module artifact of that digest. An imported AI Catalog is found by its own digest; the entries it lists are not searched |
| `type` | Entry types, for example `application/mcp-server+json` |
| `displayName`, `publisherId`, `createdAfter`, `updatedAfter`, `verified`, `trusted`, `safe`, `tags` | As before |

```bash
curl "$DIR_URL/v1/catalog?filter=digest=sha256:69e58009…"
curl "$DIR_URL/v1/catalog?filter=type=application/a2a-agent-card%2Bjson"
```

The same bytes have the same digest wherever they appear, so a `digest=` search finds every record that stores a given `SKILL.md`, card or `server.json`.

## Scans

The reconciler's A2A, MCP and Agent Skill scanners read the payload from the module artifact. A linked payload is fetched with the scanners' own fetcher, under its size limit and its `allow_private_endpoints` and `allow_insecure_transport` settings, and checked against the artifact's digest and size. With `disable_endpoint_scan`, linked payloads are not fetched, so they are not scanned. Records from before OASF 1.2.0, which have no artifact, are scanned from their module data as before.

The web UI shows an entry's document by fetching its `url`, with the digest next to it.

## Related documentation

- [Import and Export](dir-component-import.md): the import kinds and export formats
- [CLI Reference: Export Operations](dir-cli-reference.md#export-operations): `dirctl export` flags
- [Records](dir-component-records-validation.md): the OASF record model
