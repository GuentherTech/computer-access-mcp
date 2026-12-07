# Quick mode reference

These settings apply to `computer-access-mcp quick`. Quick mode listens on loopback and saves nothing. The desktop agent uses a relay for remote access and saves its service URLs and tokens.

## Command-line flags

| Flag | Default | Meaning |
| --- | --- | --- |
| `-port` | `0` | HTTP port on `127.0.0.1`. Zero selects a free port. |
| `-workdir` | `.` | Default working directory for commands. Must exist. |
| `-pwsh` | Auto-detect | PowerShell executable name or path. Auto-detect prefers PowerShell 7 and falls back to Windows PowerShell 5.1. |
| `-computer-use` | `true` | Adds Windows desktop tools alongside PowerShell. Set `-computer-use=false` to disable them. |

`COMPUTER_ACCESS_TOKEN` overrides the generated bearer token. The value must contain at least 32 characters and no whitespace. Generated tokens contain 32 cryptographically random bytes encoded as URL-safe base64. The server prints the token once at startup and does not persist it.

## MCP endpoint

The endpoint is `/mcp`. Every request requires `Authorization: Bearer <token>`. Tokens in query parameters are not accepted. Invalid or missing credentials return HTTP 401 with a bearer authentication challenge.

The server uses the [official Go MCP SDK](https://github.com/modelcontextprotocol/go-sdk) with stateless Streamable HTTP and JSON responses. It does not create persistent MCP sessions or an SSE stream. Requests with an `Origin` header return HTTP 403. Request bodies are limited to 1 MiB.

## PowerShell tool

The built-in command tool is `powershell`. On Windows, Quick mode also exposes the [desktop tools](reference.md#windows-desktop-control) by default.

| Parameter | Required | Meaning |
| --- | --- | --- |
| `script` | Yes | PowerShell script, up to 24 KiB of UTF-8 text. |
| `working_directory` | No | Absolute working directory. Defaults to `-workdir`. |
| `timeout_seconds` | No | Integer from 1 to 120. Zero or omission selects 60 seconds. |

Example arguments:

```json
{
	"script": "Get-ChildItem -LiteralPath .; Get-Content -Raw -LiteralPath './README.md'",
	"working_directory": "C:\\CodingCool\\GuentherTech\\Projects\\computer-access-mcp",
	"timeout_seconds": 30
}
```

The response contains `stdout`, `stderr`, `exit_code`, `timed_out`, `truncated`, and `duration_ms`. It appears in both MCP structured content and a text content block. Failed commands set MCP `isError` to `true`.

Each call starts a fresh PowerShell process with `-NoProfile` and `-NonInteractive`. Variables, directory changes, and shell state do not persist across calls. The default error action is `Stop`. Unhandled PowerShell errors return exit code 1. An explicit `exit` or a nonzero final native program exit code is reflected in `exit_code`.

The server captures up to 128 KiB for each of stdout and stderr, then drains and discards further output. The `truncated` field reports discarded output. Text is returned as UTF-8.

Up to four commands execute concurrently. Additional calls wait until a slot is free. The command timeout starts after a slot becomes available. On timeout or request cancellation, the server terminates the PowerShell process and its descendants. Windows uses `taskkill /T /F`. Unix uses a process group. Processes intentionally detached into another process group on Unix can outlive the call. `timed_out` is true only when `timeout_seconds` expires, not when the client disconnects or the service's credentials change.

A script can start a background process and exit. If that process shares the console, for example `Start-Process -NoNewWindow`, the call returns about 2 seconds after the script exits with the output captured up to that point. Later output from the background process is discarded. `Start-Process -WindowStyle Hidden` returns immediately.

The server removes `COMPUTER_ACCESS_TOKEN` from the command's environment. This does not isolate commands from the account or prevent them from accessing other secrets available to that account.

## Client instructions and permissions

The MCP initialization response directs clients to use `powershell` for command-line operations on this PC, including file reads, writes, searches, program execution, and system inspection. When enabled, the `desktop_` tools provide graphical interaction.

These are instructions for the client model. They do not prevent a client from invoking its other tools. The server itself provides no separate file tools, filesystem sandbox, command allowlist, or per-command approval dialog. PowerShell runs with the permissions of the account that launched the server.

## Startup and shutdown

The server prints the local MCP URL and bearer token at startup. Ctrl+C cancels active commands and closes the HTTP listener.
