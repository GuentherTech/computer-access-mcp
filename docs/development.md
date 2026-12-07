# Development

## Build

Install Go 1.25 or later on Windows, then build:

```powershell
go build -o dist/computer-access-mcp.exe .
```

That build opens a console window. Run `make build` to produce the desktop app and the portable `dist/computer-access-assist.exe` helper without console windows. The checked-in Windows resource file supplies the icon, so normal builds need no resource compiler.

## Build the installer

Install GNU Make and Inno Setup on the build PC. See [Inno Setup 6](https://jrsoftware.org/isinfo.php). Then run the installer build.

```powershell
make installer
```

This writes `dist/computer-access-setup.exe`. It installs the desktop app, the portable Quick Assist helper, a Start menu shortcut, and the standard Inno Setup uninstaller.

The Makefile looks for Inno Setup in its default install folder. To use a different path, set `ISCC`.

```powershell
make installer ISCC="C:/Tools/Inno/ISCC.exe"
```

The installer definition is [installer/setup.iss](../installer/setup.iss). There are no PowerShell build, install, or uninstall scripts.

## Version and icon

The application version lives in `assets/app.rc`. After changing it or the icon artwork, run `make icons` to regenerate the icon and Windows resources. This step needs GNU windres. The installer reads its version from the built EXE.

## Test

```powershell
make test
```

This runs `go test ./...` and `go vet ./...`. The PowerShell tests use PowerShell 7 or Windows PowerShell 5.1. The tests cover PowerShell through the local server and relay, independent services, credential rotation, restart persistence, request cancellation, and authentication.

The default test suite checks desktop tool discovery and input validation without interacting with the desktop.

To test screenshot capture, clicks, Unicode typing, and session cleanup over MCP on an unlocked Windows desktop, run the interactive test. It opens and focuses a temporary test window.

```powershell
$env:TEST_DESKTOP_INPUT = '1'
go test -run '^TestDesktopInput$' -v
Remove-Item Env:TEST_DESKTOP_INPUT
```

## Run a relay locally

```powershell
.\dist\computer-access-mcp.exe relay
.\dist\computer-access-mcp.exe agent -relay http://127.0.0.1:8788
```

The relay listens on `127.0.0.1:8788` and saves its registry to `relay-data/registry.json`. See [Railway deployment](deploy.md) for a hosted relay.
