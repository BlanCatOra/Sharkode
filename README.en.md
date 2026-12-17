# Sharkode Community

[Official website](https://sharkode.cn/) · [中文](README.md) · [Report an issue](https://github.com/challmy/Sharkode/issues/new/choose)

Your coding agent pauses for confirmation while you're away from your computer. Open the notification on your phone, read the conversation in its original window, then dictate a reply or edit it with the virtual keyboard. Your code and the AI session stay on your Mac or Windows PC.

![Voice drafts, keyboard and trackpad](docs/images/input.png)

**Personal, non-commercial use only.** You may study, modify, build and run the software for yourself. Commercial use, internal business use and redistribution require prior written permission, subject to the exceptions in the [license](LICENSE.md). Third-party components retain their own licenses.

## Try a connection test

Use Go 1.26.2. From the repository root, run the peer connection tests with no phone or Sharkode account.

```sh
cd Peer
go test -count=1 -v -run '^TestConnection(Progress|Kinds)$' .
```

The tests check connection progress and network classification. They do not measure your carrier’s real-world connection success rate.

## Explore the code

- [Apple client](Phone/) and [Android client](Android/) display the remote screen and send input.
- [macOS](Mac/) and [Windows](Windows/) capture a window or desktop.
- [Peer](Peer/) handles WebRTC connectivity. [Cloud](Cloud/) handles pairing, signaling and policy-controlled fallback.

On Android, **Settings → Built-in Tailscale** runs an embedded [Tailscale](https://github.com/tailscale/tailscale) `tsnet` node inside the app. Sign in with an auth key or a browser login link to join your tailnet for the Tailscale direct path; it does not install the Tailscale app or occupy the system VPN slot. While connected, you can pick an Exit Node (optionally keeping its LAN reachable), accept subnet routes, inspect learned routes and the tailnet device list, and resolve MagicDNS names. These settings only affect the app's embedded socket, not system networking. Login state and routing preferences stay in app-private storage, and the node state is cleared when you sign out.

See the [build instructions](README.md#build) and [self-hosting checklist](README.md#configure) in Chinese. The source snapshot uses placeholders. Bring your own endpoints, credentials and signing configuration. Full self-hosted pairing, notifications and payments have not been validated end to end.

[Contributing](CONTRIBUTING.md) · [Credits](README.md#credits) · [Contact TYRO](mailto:chtyro@icloud.com)
