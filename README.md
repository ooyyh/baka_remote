# Baka Remote

**Baka Remote** is a Windows-first, Wails desktop workspace for transparent, user-initiated remote support. It uses the official [OpenP2P](https://github.com/openp2p-cn/openp2p) node and TCP port forwarding engine. The app stores device definitions locally; OpenP2P provides the peer network and encrypted P2P tunnel.

> This repository contains the Wails desktop client and its local controller backend. It does not include or replace OpenP2P's hosted coordination service. Devices must be registered in the OpenP2P account/network and access is limited to services explicitly configured by the user.

## Current features

- Wails v2 + React + TypeScript desktop application with a responsive, high-contrast dark workspace.
- Official OpenP2P Windows x64 release discovery and install. The downloaded asset's size and published SHA-256 digest are checked before extracting `openp2p.exe`.
- OpenP2P credentials are read from the current process environment at launch and stored using Windows DPAPI (current Windows user scope). The token is never returned to the UI after saving.
- Device list with local persistence, search, add/delete, service labels and connection status.
- User-triggered local TCP mappings to a configured peer node and destination host/port. Local listeners bind to `127.0.0.1`, not all interfaces.
- One-click Windows Remote Desktop launch (`mstsc`) for TCP/3389 mappings.
- SFTP upload/download over a temporary OpenP2P TCP/22 mapping. Passwords are session-only; existing SSH keys are checked against the current user's `~/.ssh/known_hosts`. On first use, verify the displayed SHA-256 fingerprint through a separate trusted channel before entering it for one-time confirmation.
- Built-in Windows remote-desktop MVP using OpenP2P to reach a localhost-only TCP/32189 agent. An 8-digit, five-minute pairing code and an explicit approval on the controlled computer are required before screen frames or input are sent. JPEG frames are rate-limited; keyboard state is released on disconnect, and the session closes after 30 seconds without protocol traffic.
- Start/stop a visible local OpenP2P node to make this computer available to authorized nodes in the same OpenP2P network. Share bandwidth is set to `0`.
- Windows logon startup setting for the Baka Remote desktop app.
- Backend validation tests for mapping parameters, generated node names and protected settings.

## Requirements

- Windows 10/11 x64 for the automated OpenP2P installer and RDP launcher.
- Go 1.25+, Node.js 20+, npm, and the [Wails v2 prerequisites](https://wails.io/docs/gettingstarted/installation/).
- An OpenP2P account/network token from [console.openp2p.cn](https://console.openp2p.cn). Tokens are per-user credentials; enter your own in **Settings > OpenP2P Token**. No token is bundled with this application.
- The remote OpenP2P node must be online under the same account and expose the destination service on the address configured in Baka Remote.

## Run

```powershell
cd frontend
npm install
cd ..
wails dev
```

## Build

```powershell
cd frontend
npm install
npm run build
cd ..
go test ./...
go vet ./...
wails build
```

The Wails bundle is produced in `build/bin/`.

## First-time setup

1. Open **Settings** and enter the numeric token from your OpenP2P profile.
2. Select **Official install** to download and verify the current OpenP2P Windows x64 release. You may also select an existing `openp2p.exe`.
3. Add a remote device using its exact OpenP2P node name, target host, service port and an available local port. Common presets include built-in desktop/32189, RDP/3389, SSH/22 and VNC/5900; custom TCP ports are also supported.
4. Select **Connect**. Baka Remote starts an isolated OpenP2P process and maps the chosen peer service to `127.0.0.1:<local port>`.
5. For Windows RDP, use **Open Remote Desktop**. For other clients, connect the local application to the displayed loopback address.
6. To provide access to services on this computer, open **Settings > Start local node**. Share the displayed node name only with intended OpenP2P peers, and ensure the intended local service is running.

### Built-in desktop first use

1. On the controlled Windows computer, open **Remote desktop** and start the controlled service. Baka Remote waits for the OpenP2P node to report `login ok` before binding its TCP listener to `127.0.0.1:32189` and showing a temporary pairing code.
2. On the controller, add a **Baka built-in desktop (TCP 32189)** device with the controlled node name, target `127.0.0.1`, and an available local port. Or use **Add desktop device** on the Remote desktop page.
3. Share the current pairing code over a trusted channel. Start the connection request on the controller, then explicitly approve or reject the named request on the controlled computer. The pairing code is consumed on approval; refresh it from the controlled page before another attempt.
4. The controller displays JPEG screen frames and sends mouse/keyboard input only while the approved session is active. The approval list shows the local tunnel address, not a verified remote identity; confirm who initiated the request out-of-band. Ending the session, closing either app, or a 30-second transport timeout revokes the session.

### SFTP first use

Configure an SSH device with the remote node name, target host and TCP/22 port. In **File transfer**, select that device, enter the SSH username/password and remote path, then choose upload or download. On the first connection, verify the displayed `SHA256:` host-key fingerprint through a separate trusted source, paste the full fingerprint into the one-time confirmation field, and retry. A recorded host-key change is rejected even when a fingerprint is entered. The SSH password is cleared after each transfer, and the temporary local OpenP2P tunnel closes when transfer ends or is cancelled.

## Storage and network notes

- Settings live in the current user's application config directory (`BakaRemote/settings.dat`). On Windows, the settings document is protected with DPAPI. OpenP2P runs in a unique temporary working directory so its own `config.json` and logs do not persist the token alongside the application.
- A one-time `BAKA_REMOTE_BOOTSTRAP_TOKEN` environment variable can initialize a local install; startup unsets it, saves it into DPAPI-protected settings, and removes that variable from OpenP2P child processes. Regular use should enter the token through Settings.
- Each outbound connection uses a unique ephemeral local OpenP2P node identity to avoid colliding with the local host node name.
- Baka Remote does not install a background host agent or Windows service. Local-node availability is visible in the running desktop application and ends when the app exits.
- OpenP2P provides the peer network and TCP transport. The built-in desktop flow is a Windows-only MVP with JPEG screen frames and validated mouse/keyboard events; Windows RDP via `mstsc` remains available separately.
- Session-history navigation is currently a planned UI area and is not represented as a working feature.

## Verification

```powershell
go test ./...
go vet ./...
cd frontend
npm run build
```

OpenP2P project: <https://github.com/openp2p-cn/openp2p>
