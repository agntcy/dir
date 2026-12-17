---
icon: material/robot-outline
---

# MCP Server

The [Model Context Protocol (MCP)](https://modelcontextprotocol.io/) server for Directory
lets AI assistants and IDEs work with OASF agent records. It is part of the
[`dir-mcp`](https://github.com/agntcy/dir-mcp) project.

Use it to:

- Read OASF schemas and validate agent records.
- Search, push, and pull records on a Directory server.
- Verify record signatures and domain name ownership.
- Import from and export to MCP, A2A, Agent Skills, and GitHub Copilot formats.
- Run guided workflows (MCP prompts) to create, validate, and publish records.

The server uses the [Directory client](dir-sdk-go.md) to connect to a Directory server.
For the full OASF schema, see the [OASF documentation](https://docs.agntcy.org/oasf/open-agentic-schema-framework/).

## Setup

The server is a standalone program called `dir-mcp`. It talks to your IDE over STDIO.
You can install it as a plugin, run it with `npx`, or run it as a binary or Docker image.

### Marketplace plugin

The `agntcy-dir` plugin is available for Cursor and Claude Code. It adds the MCP server and
ready-made skills and rules. You need [Node.js](https://nodejs.org/) 18 or later.

The plugin is not in a central store. Add the
[`agntcy/dir-mcp`](https://github.com/agntcy/dir-mcp) repository as a marketplace source,
then install the plugin.

There is no `agntcy-dir` plugin for Gemini CLI or Codex CLI. For these clients, add the
MCP server to the client's configuration file. It does not include the skills and rules.

=== "Cursor"

    1. Open the **Plugins** panel from the command palette (**Open Plugins**).
    2. Select **Browse Marketplace**, then **Add Marketplace**, then **Import from GitHub**.
    3. Enter `github.com/agntcy/dir-mcp`.
    4. In the new marketplace, install `agntcy-dir`.

=== "Claude Code"

    Run these commands in a terminal:

    ```bash
    claude plugin marketplace add https://github.com/agntcy/dir-mcp
    claude plugin install agntcy-dir@agntcy-dir-mcp
    ```

    You can also use the UI. Add `agntcy/dir-mcp` in the **Manage plugins** panel, then install
    `agntcy-dir` from the **Plugins** tab. The Claude desktop app has the same marketplace in its
    plugin browser.

=== "Gemini CLI"

    Add the server to `~/.gemini/settings.json`. For one project, use
    `.gemini/settings.json` in the project root.

    ```json
    {
      "mcpServers": {
        "dir-mcp-server": {
          "command": "npx",
          "args": ["-y", "@agntcy/dir-mcp"]
        }
      }
    }
    ```

=== "Codex CLI"

    Add the server to `~/.codex/config.toml`. Codex reads MCP servers from this
    global file only.

    ```toml
    [mcp_servers.dir-mcp-server]
    command = "npx"
    args = ["-y", "@agntcy/dir-mcp"]
    ```

On first run, the plugin downloads the server binary and a `dirctl` binary. The plugin
reads the Directory server settings from `dirctl` contexts in `~/.config/dirctl/config.yaml`.
Use the `configure-dir-mcp` skill to create and switch contexts in chat.

### npx

Use `npx` to download and run the server. You need Node.js 18 or later.

```json
{
  "mcpServers": {
    "dir-mcp-server": {
      "command": "npx",
      "args": ["-y", "@agntcy/dir-mcp"]
    }
  }
}
```

### Binary

1. Download `mcp-server-<os>-<arch>` from the
   [dir-mcp releases](https://github.com/agntcy/dir-mcp/releases/latest).
2. Make the file executable (`chmod +x`). You can rename it to `dir-mcp`.
3. Add the server to your IDE's MCP configuration. Use the absolute path to the binary.

**Example Cursor configuration (`~/.cursor/mcp.json`):**

```json
{
  "mcpServers": {
    "dir-mcp-server": {
      "command": "/absolute/path/to/dir-mcp"
    }
  }
}
```

### Docker Image

Add the server to your IDE's MCP configuration with Docker.

**Example Cursor configuration (`~/.cursor/mcp.json`):**

```json
{
  "mcpServers": {
    "dir-mcp-server": {
      "command": "docker",
      "args": [
        "run",
        "--rm",
        "-i",
        "ghcr.io/agntcy/dir-mcp:latest"
      ]
    }
  }
}
```

## Tools

{% include-markdown "https://raw.githubusercontent.com/agntcy/dir-mcp/main/docs/directory-mcp.md"
   start="## Tools"
   end="## Setup"
   comments=false
%}

## Configuration

You can set the options below as environment variables in the `env` block of your MCP configuration.

### Local Directory Daemon

{% include-markdown "https://raw.githubusercontent.com/agntcy/dir-mcp/main/docs/directory-mcp.md"
   start="### Local Directory Daemon"
   comments=false
%}
