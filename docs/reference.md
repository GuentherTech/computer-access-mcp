# Agent and relay reference

## Commands

`computer-access-mcp` defaults to `agent` mode. The subcommands are `agent`, `relay`, and `quick`.

### Agent flags

| Flag | Default | Meaning |
| --- | --- | --- |
| `-relay` | Saved address or build-time default | Relay origin. Required for remote access. HTTPS is required except on loopback. |
| `-config` | User config directory, `ComputerAccess/agent.dat` | Saved agent configuration. |
| `-port` | `17877` | Private activation port on `127.0.0.1`. |
| `-open` | `true` | Shows the local Gio desktop window. False starts in the tray without a window. |
| `-headless` | `false` | Runs without the desktop window or tray. |
| `-workdir` | Current user's home directory | Default PowerShell working folder. |
| `-pwsh` | Auto-detect | PowerShell executable name or path. Auto-detect prefers PowerShell 7 and falls back to Windows PowerShell 5.1. |
| `-computer-use` | Saved setting, `true` for new agents | Enables Windows desktop tools for every service. Explicit `-computer-use=false` disables them. |

`COMPUTER_ACCESS_ENROLLMENT_KEY` supplies an optional relay enrollment key. The key is saved in the private agent configuration. The settings screen can also set it.

`main.defaultRelayURL` is a build-time string set with Go's `-ldflags -X` option. It provides the first-run relay address for distributed agents.

The Windows desktop app uses Gio. Closing its window destroys the main window while the agent and tray remain running. The tray Open action creates the window again. When another instance starts, it sends an authenticated request to the loopback endpoint `POST /api/show` to activate the existing window. The endpoint checks the HTTP Host and Origin.

### Relay flags

| Flag | Default | Meaning |
| --- | --- | --- |
| `-listen` | `0.0.0.0:$PORT` when set, otherwise `127.0.0.1:8788` | HTTP listener. Railway terminates public HTTPS. |
| `-public-url` | `RELAY_PUBLIC_URL`, otherwise `https://$RAILWAY_PUBLIC_DOMAIN` | Public relay origin. Required for a non-loopback listener. |
| `-data` | `$RAILWAY_VOLUME_MOUNT_PATH/registry.json`, otherwise `relay-data/registry.json` | Persistent device and route database. |
| `-max-devices` | `1000` | Maximum enrolled devices. |

`RELAY_ENROLLMENT_KEY` restricts enrollment of new devices when set. Existing devices authenticate with their own device secret. Without an enrollment key, any device can enroll until the device limit is reached. The relay has no account or sign-in requirement.

Explicit flags override these environment defaults. When `RAILWAY_SERVICE_ID` is set, the relay requires an attached Railway volume. The repository's `railway.json` configures the native Go build, relay start command, and `/healthz` deployment check. See [Railway deployment](deploy.md).

`GET /healthz` returns `ok`. Control endpoints register device manifests and open authenticated agent WebSocket connections. There is no public device-listing or device-management endpoint.

## Service identities and credentials

Each service has an internal ID, a public URL ID, a random password, an enabled state, and a built-in PowerShell MCP handler. The public address is `<relay-origin>/s/<url-id>`.

The agent generates and saves service IDs and passwords before exposing services. The URL stays stable across disconnects, failed enrollment, upgrades, and restarts. A corrupt saved configuration causes an error rather than creating replacement identities.

| Action | URL | Password |
| --- | --- | --- |
| Agent or service off/on | Preserved | Preserved |
| Agent or relay restart | Preserved | Preserved |
| Edit service name | Preserved | Preserved |
| Regenerate password | Preserved | Replaced |
| Regenerate URL | Replaced | Preserved |
| Delete service | Revoked | Revoked |

Clients authenticate with `Authorization: Bearer <service-password>`. Passwords in query strings are not accepted. Each service uses a separate password. The agent and relay both validate credentials. The agent also validates the current public URL ID, so a stale relay manifest cannot restore a revoked URL or password.

Changing the relay address in Settings or with `agent -relay` updates the origin of each service URL. The agent reconnects using its saved device credentials, service paths, and bearer tokens. Deleting the agent configuration discards its identities. Windows DPAPI configuration files are tied to the Windows user and machine; copying the file to a different PC does not migrate it.

## PowerShell services

All services expose the built-in PowerShell MCP server. The public service root maps to `/mcp`. The server uses the `powershell` tool and [execution behavior](quick-mode.md#powershell-tool). MCP instructions direct clients to use PowerShell for command-line work and the optional `desktop_` tools for graphical interaction.

Service names are editable directly in the service panel with Save changes and Cancel. Adding a service requires only a name. Local HTTP destinations and upstream bearer tokens are no longer supported. Existing saved HTTP proxy services are removed on upgrade without changing PowerShell service identities.

## Administrator mode

`activate_uac` is available on the Windows tray agent when the main computer is exposed. Call with `{"action":"start"}` to request Windows administrator approval, then check `{"action":"status"}`. Once the mode is `administrator`, local PowerShell and desktop calls for the requesting MCP service use the elevated worker. Clients sharing the service token share its mode. Start a fresh desktop session after changing modes. Quick Assist computers use their own permissions.

The worker uses the approving Windows account's home folder by default. It looks for PowerShell 7 under Program Files and otherwise uses Windows PowerShell. Call `{"action":"stop"}` to end the session. It also ends if the service loses its relay connection, its credentials change, or its local access is disabled. Other MCP services keep using their regular permissions.

## Windows desktop control

Desktop control is a device-wide setting. It exposes these tools on the same authenticated endpoint as PowerShell. Quick Assist uses the main PC's **Allow desktop control** setting for every new session. Changing the setting ends active Quick Assist sessions so the next pairing uses the new setting. The Windows desktop must be signed in and unlocked.

| Tool | Result |
| --- | --- |
| `desktop_start_session` | Starts a session and returns a session ID. The optional `pointer_mode` is `mouse` by default. `touch` sends native taps. `shared_mouse` leaves the pointer at the click location and requires the user's permission. |
| `desktop_list_windows` | Lists titled windows and marks which ones are foreground or minimized. |
| `desktop_focus` | Restores a minimized window and verifies that the selected window is foreground. |
| `desktop_capture` | Returns a JPEG of the foreground window's monitor, its pixel dimensions, and a capture ID. |
| `desktop_click` | Taps or clicks a pixel in the latest capture, measured from the top-left of that image. |
| `desktop_keys` | Types Unicode text or sends a shortcut such as `["ctrl", "a"]`. Supply one of `text` or `keys`. |
| `desktop_end_session` | Closes the session and removes the border and pointer. |

There is one active session per desktop. The session expires after 90 seconds without a successful capture or action. Ending the Quick Assist connection, disabling desktop control, or closing the host also closes the corresponding session. A stateless MCP client can disappear between calls. If it does, the session expires at the idle deadline.

Each input action consumes its capture ID. Changing focus with `desktop_focus` invalidates any previous capture. Windows may deny an activation request, in which case the tool reports the failure. A change in target window, window geometry, monitor, or last input invalidates the capture. Mouse clicks require the point to be on the foreground target. The Windows input result confirms event submission. Confirm application changes with another capture before retrying. Elevated apps may block input from a standard process.

Mouse mode sends a native mouse click and restores the previous pointer position if the pointer is still at the target. The pointer may briefly move during input. Touch mode uses native touch injection. Some apps ignore touch input, and Windows can promote a tap to a mouse click. Shared mouse mode leaves the pointer at the target.

Reconnect the MCP client after changing desktop settings to refresh its tool list.

## Connections and limits

The agent reconnects to the relay automatically with a backoff of up to 15 seconds. All services share one outbound WebSocket, with a separate multiplexed stream for each HTTP request. Updates synchronize over an authenticated HTTP control request without reconnecting unrelated services.

The limit is 32 services per device. Hosted relay limits are 16 concurrent public requests per device, 256 concurrent public requests per relay process, 16 MiB public request bodies, and 130 seconds per public request. HTTP responses stream through the relay, including SSE. Public WebSocket service upgrades return HTTP 501. The agent's own outbound WebSocket is supported.

Turning off a service, changing its credentials, or deleting it cancels its active executions. Renaming a service does not. Turning the agent off cancels all service executions and closes the outbound connection. Credentials remain saved. Quitting and restarting restores the saved on/off state.

The relay runs as one process with one active connection per device. A new connection replaces that device's previous connection. Multiple relay replicas require a shared registry and cross-node connection routing, which are not included.

## Storage and trust

The agent uses an OS file lock to prevent concurrent processes from modifying the same configuration. Configuration updates use a temporary file, a disk sync, and replacement of the previous file. Failed saves leave the previous in-memory configuration active.

On Windows, the entire private configuration is encrypted with current-user DPAPI. On Unix, it is a private file with mode `0600` inside a directory created with mode `0700`. The relay stores device credential hashes, service password hashes, public route IDs, enabled states, and device names. It does not store plaintext service passwords.

The relay terminates HTTPS and can see proxied requests, credentials presented by clients, and responses. Its operator is trusted. The application does not add end-to-end encryption through the relay or retain a command audit history.

PowerShell runs with the permissions of the process handling the call. Anyone with a PowerShell service URL and password can execute commands with that service's current permissions, including administrator permissions while its approved worker is active.

The desktop tools report locked desktops and input delivery failures as MCP tool errors. PowerShell access is independent of desktop control.
