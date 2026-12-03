# Computer access

Computer access lets an AI assistant work on your Windows PC. The `powershell` tool reads and edits files, runs programs, and checks on the machine. Optional Windows desktop control adds screenshots, mouse clicks, and keyboard input.

It gives you a URL and a token. You paste both into any MCP client that supports Streamable HTTP with bearer token authentication, and the assistant can reach your PC from anywhere.

## Get started

1. Run `computer-access-setup.exe`. It installs for your Windows account only, needs no admin rights, and includes cloudflared. Tick **Start at login** if you want the app running all the time.
2. Open **Computer access** from the Start menu. It creates your first service.
3. In your MCP client, add a server with the service's URL and token. Choose Streamable HTTP as the transport and Bearer Token as the authentication.

Computer access uses PowerShell 7 when available and falls back to Windows PowerShell 5.1.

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
2. Copy `computer-access-assist.exe` from the Computer Access installation folder to the other Windows PC. The helper runs directly and uses whichever supported PowerShell version is available there.
3. On the other PC, open the helper and enter the code. Select **Allow access** to allow PowerShell commands under the signed-in Windows account. The session includes desktop control when **Allow desktop control** is enabled in Settings on the main PC.
4. In the main app, check that the computer appears under **Connected computers**. It starts with its Windows hostname as the label. Use **Rename** to change it. Pair each additional computer with its own code.

Keep the same URL and bearer token in your MCP client. Every enabled service in the main app can reach the assisted computers. Call `list_devices` to find their labels and IDs. For example, pass `{"device":"Front desk","script":"hostname"}` to `powershell`. For remote desktop tools, call `device_list_tools` with the device label or ID, then use `device_call_tool` with that same device. Start and end the desktop session on that device.

To hide the main PC, clear **Expose this computer** in **Settings** and select **Save**. Assisted computers stay available, and PowerShell calls need an explicit `device`. Either side can select **End Session**. Closing the helper also ends the session. After changing **Allow desktop control** on the main PC, pair again to use the new setting.

Short codes use the Computer Access hosted relay for lookup. In Cloudflare mode, MCP traffic still uses your Cloudflare tunnel. If you use a self-hosted relay, update it to a build that supports short codes and set `COMPUTER_ACCESS_PAIRING_RELAY` to its base URL on the helper PC before opening the helper. The relay keeps your existing MCP URLs when you retain its registry and public hostname.

## Enable desktop control

1. In Computer access, open **Settings** and select **Allow desktop control**.
2. Select **Save**, then reconnect your assistant so it discovers the `desktop_` tools.
3. Leave the Windows desktop unlocked.

During a desktop session, a blue border marks the active monitor. A blue cursor marks the assistant's target and a ripple confirms each click. By default, the tool sends a mouse click and restores the previous pointer position. The Windows pointer may briefly move during delivery.

The assistant starts with `desktop_start_session`, lists windows with `desktop_list_windows`, and uses `desktop_focus` to bring a background or minimized window forward. It then calls `desktop_capture` on that window. Each capture authorizes one `desktop_click` or `desktop_keys` call. Capture again to check what happened, and call `desktop_end_session` when finished. Your MCP client and model must support image results.

## Limits

- Each call starts a fresh PowerShell process. Variables and the current folder don't carry over between calls.
- A call can run for at most 2 minutes. For longer work, the assistant starts a background process and checks on it later.
- Up to four commands run at once, across all services. Others wait their turn.
- A Windows desktop supports one active session at a time. It ends automatically after 90 seconds without a successful capture or action.
- The desktop app runs on Windows only.
- Command and computer-use call history is not retained.

## Try it without installing

`computer-access-mcp quick` starts a temporary server in a console window. It prints a URL and token and stops when you press Ctrl+C. It saves nothing, and it needs cloudflared on your PATH. See [Quick mode](docs/quick-mode.md).

## More documentation

- [Reference](docs/reference.md) covers command-line flags, how credentials work, and limits.
- [Quick mode](docs/quick-mode.md) explains the `powershell` tool in detail.
- [Deploy the relay](docs/deploy.md) covers setting up a hosted relay on Railway.
- [Development](docs/development.md) covers building from source, building the installer, and running tests.
