# Computer access

Computer access lets an AI assistant work on your Windows PC. The `powershell` tool reads and edits files, runs programs, and checks on the machine. Optional computer use with Cua Driver adds tools to inspect and operate desktop apps.

It gives you a URL and a token. You paste both into any MCP client that supports Streamable HTTP with bearer token authentication, and the assistant can reach your PC from anywhere.

## Get started

1. Install [PowerShell 7](https://learn.microsoft.com/powershell/scripting/install/installing-powershell-on-windows) if you don't have it.
2. Run `computer-access-setup.exe`. It installs for your Windows account only, needs no admin rights, and includes cloudflared. Tick **Start at login** if you want the app running all the time.
3. Open **Computer access** from the Start menu. It creates your first service.
4. In your MCP client, add a server with the service's URL and token. Choose Streamable HTTP as the transport and Bearer Token as the authentication.

Closing the window keeps the app running in the system tray. Use the tray menu to reopen it, turn access off, or quit. Quit before you upgrade or uninstall.

## How you connect

The app offers two ways to reach your PC, and you pick one under **Settings**.

**Cloudflare tunnel.** This is the default and needs no setup. The app starts a free Cloudflare Quick Tunnel, with no account or domain. The downside is that Cloudflare assigns a new address every time the tunnel restarts, such as after a reboot, a dropped connection, or turning access off and on. When that happens, copy the new URL into your client. The token stays the same.

**Hosted relay.** Use our deployment at [computer-acesss.gtinc.ca](https://computer-acesss.gtinc.ca) for stable service URLs. You can also [deploy your own relay](docs/deploy.md).

### Connect to our hosted relay

1. Open **Settings** in the desktop app and select **Hosted relay**.
2. Set **Relay URL** to `https://computer-acesss.gtinc.ca`.
3. Leave **Enrollment key** blank. This deployment has no enrollment key configured.
4. Select **Save**, then **Start** if access is stopped.
5. Copy the service's URL and token into your MCP client using **Streamable HTTP** and **Bearer Token** authentication.

Each service still requires its generated bearer token. The enrollment key only controls registration of new devices.

## Services

A service is one MCP endpoint with its own URL and token. All services run PowerShell as you. Separate services let you give each assistant its own credentials, so you can cut one off without touching the others.

In the app you can add services, rename them, and turn each one on or off. **Stop** turns off all of them. Rotating a URL or token cuts off the old one immediately, and deleting a service revokes both.

## Enable computer use

1. Install [Cua Driver for Windows](https://cua.ai/docs/cua-driver/quickstart).
2. In Computer access, open **Settings** and select **Computer use with Cua**.
3. Leave **Cua Driver executable** blank to search PATH and Cua's standard Windows install folder. For other locations, enter the full executable path.
4. Select **Save** and reconnect your assistant so it discovers the new tools.

Every service exposes the desktop and session tools supported by the installed Cua Driver, with a `cua_` prefix, alongside `powershell`. The assistant can read app state, receive screenshots, click, and type. It operates browser windows through the same desktop controls. Browser profile setup, driver configuration, updates, and recording tools are excluded from the model's catalog.

Use `cua_start_session` to begin a named task, repeat its label on calls that accept `session`, inspect it with `cua_get_session` or `cua_list_sessions`, and finish with `cua_end_session`. Sessions share one driver connection; each assistant should manage only its own named task.

Visible desktop tasks default to screenshots and pixel targeting: observe, act, then capture again to verify. The accessibility tree is optional with `include_accessibility=true`, bounded to 250 elements and depth 12. A query or explicit tree bounds also opts in. Locked-desktop and input-delivery failures require stopping and reporting, without silently switching to PowerShell or an API.

Screenshots use JPEG to reduce payload size while preserving their pixel dimensions and action coordinates. Set `image_format` to `png` for PNG output. Desktop captures default to `image_only=true`. Set `image_only=false` to include the driver's text and structured metadata. Window snapshots return only the image by default; requesting accessibility includes its tree.

Your MCP client must pass image tool results to a vision-capable model. Cua's bundled guides are available as MCP resources on driver versions that provide them.

The app starts `cua-driver mcp` on the first authenticated request and shares that process across services. Cua Driver is installed and updated separately. Run the app in your signed-in Windows desktop session. Background interaction depends on the target application.

If Cua cannot start, the endpoint returns HTTP 503. Correct the executable path or disable computer use to restore the PowerShell-only endpoint. See [computer use reference](docs/reference.md#computer-use-with-cua).

Before computer use, the assistant must read `computer-access://guides/computer-use` or call `computer_read_guide`. The guide adapts Hermes Agent's capture, element targeting, verification, and escalation workflow to these tools. It returns a `guide_receipt` required on every Cua call. Calls without a valid receipt are refused before reaching Cua. Receipts belong to a service and driver connection; read again after a driver restart.

## Limits

- Each call starts a fresh PowerShell process. Variables and the current folder don't carry over between calls.
- A call can run for at most 2 minutes. For longer work, the assistant starts a background process and checks on it later.
- Up to four commands run at once, across all services. Others wait their turn.
- Cua tool calls run one at a time across all services. They have a 25-second limit and wait at most two seconds for another call to finish.
- The desktop app runs on Windows only.
- Command and computer-use call history is not retained.

## Try it without installing

`computer-access-mcp quick` starts a temporary server in a console window. It prints a URL and token and stops when you press Ctrl+C. It saves nothing, and it needs cloudflared on your PATH. See [Quick mode](docs/quick-mode.md).

## More documentation

- [Reference](docs/reference.md) covers command-line flags, how credentials work, and limits.
- [Quick mode](docs/quick-mode.md) explains the `powershell` tool in detail.
- [Deploy the relay](docs/deploy.md) covers setting up a hosted relay on Railway.
- [Development](docs/development.md) covers building from source, building the installer, and running tests.
