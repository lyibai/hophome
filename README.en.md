# HopHome (一跳到家)

Control your own computers from any browser, wherever you are. No account, no admin console, and the relay cannot see your screen. [中文说明](README.md) is the full version.

> **This is a first prototype.** It has had no independent security review. Use it on unimportant computers first. The interface is currently in Chinese only.

## How it works

HopHome keeps several routes open, measures them continuously and uses the faster one:

1. **Direct**, between your two devices.
2. **Through another computer of yours**, when a direct connection is not possible.
3. **Through a relay**, which only forwards encrypted data.

If a route drops, the session moves to another one and resends whatever was lost.

Pairing is by a one-time QR code. Traffic is encrypted end to end with the Noise protocol (X25519, AES-256-GCM, SHA-256). The list of allowed devices lives only on the computer being controlled. A relay can still see IP addresses, connection times and traffic volume, and you must trust the site that serves the web interface. See the [security design](docs/SECURITY.md) (in Chinese).

## Try it

There is no public relay yet, so you need a server with a domain name. Building needs Go 1.26 or later; the required packages are listed in `build.sh`.

```sh
# On the server (open TCP 80 and 443, and UDP 3478)
CGO_ENABLED=0 go build -o dist/hophome-relay ./cmd/hophome
./dist/hophome-relay relay -domain relay.example.com

# On the computer you want to control
./build.sh linux
./dist/hophome setup -relay https://relay.example.com
./dist/hophome run      # scan the QR code it prints
```

## Status

- Linux (X11) hosts work and are covered by automated tests.
- Windows hosts compile but have not been tried on a real Windows computer.
- macOS hosts are not supported yet.
- The web interface has been tested in Chromium only.
- Cross-region speed has not been measured yet.

Licensed under [AGPL-3.0](LICENSE).
