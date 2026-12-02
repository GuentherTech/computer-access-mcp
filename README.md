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

## Assist another computer

1. Open **Quick Assist** in the desktop app and select **Start Session**. Share the 10-character code. It expires after five minutes and can only be used once.
2. Copy `computer-access-assist.exe` from the Computer Access installation folder to the other Windows PC. The helper runs directly and requires PowerShell 7.
3. On the other PC, open the helper and enter the code. Select **Allow access** to allow PowerShell commands under the signed-in Windows account. If Cua Driver is installed, select **Allow desktop control with Cua Driver** before granting access to enable desktop tools as well.
4. In the main app, check that the computer appears under **Connected computers**. It starts with its Windows hostname as the label. Use **Rename** to change it. Pair each additional computer with its own code.

Keep the same URL and bearer token in your MCP client. Every enabled service in the main app can reach the assisted computers. Call `list_devices` to find their labels and IDs. For example, pass `{"device":"Front desk","script":"hostname"}` to `powershell`. For remote desktop tools, call `device_list_tools` with the device label or ID, then use `device_call_tool` with that same device. Read `computer_read_guide` on that device before calling its Cua tools.

To hide the main PC, clear **Expose this computer** in **Settings** and select **Save**. Assisted computers stay available, and PowerShell calls need an explicit `device`. Either side can select **End Session**. Closing the helper also ends the session.

Short codes use the Computer Access hosted relay for lookup. In Cloudflare mode, MCP traffic still uses your Cloudflare tunnel. If you use a self-hosted relay, update it to a build that supports short codes and set `COMPUTER_ACCESS_PAIRING_RELAY` to its base URL on the helper PC before opening the helper. The relay keeps your existing MCP URLs when you retain its registry and public hostname.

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
