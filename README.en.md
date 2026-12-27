# HopHome (一跳到家)

**Away from home, one hop from your computer.** Control your own computers from any browser. No account, no admin console, and relays cannot see your screen.

[中文](README.md) · [Security design (Chinese)](docs/SECURITY.md) · [Share a relay](docs/RELAY.en.md) · [Contributing](CONTRIBUTING.en.md)

> **This is a trial version.** It has had no independent security review, and the Windows and macOS builds have not been tried on real computers. Use it on unimportant computers first.

## Why

Remote control across regions is often slow because the picture takes a detour through a distant server. HopHome keeps several routes open, measures them continuously and uses the fastest:

| Route | When | Whose network |
|---|---|---|
| Direct | both networks allow it | yours |
| Through another computer of yours | no direct route, but another computer is online | yours |
| Through a relay | the others fail or are slower; several relays stay connected | the relay's |
| Through two relays | one near you and one near the computer, used only when it is faster | the relays' |

If a route drops, the session moves to another one and resends whatever was lost. There are no cross-region measurements yet, so no numbers are given here.

## What it does

- **Remote desktop** with mouse, keyboard, touch, clipboard, sound and several screens.
- **Lock screen**: on Windows, install it as a system service (`hophome install -system`, as administrator) to control the lock screen, sign-in screen and administrator prompts.
- **Made for phones**: a row of keys phones lack (Esc, Ctrl, Alt, arrows), paste from the phone, and trackpad or direct tapping.
- **Asleep?** The list shows which computers are online. Another computer of yours on the same network can send a Wake-on-LAN signal (not yet tried on a real sleeping computer).
- **Files**: upload, download, rename and delete, including whole folders. Transfers resume by themselves after a lost connection. Drop a file on the remote screen to send it to that computer's Downloads folder.
- **Terminal** in the browser. It reconnects by itself, and running commands are not interrupted.
- **Lock on leave**: the computer locks when you disconnect, or a minute after the connection is lost. Works on Windows installed as a system service and on Linux X11 desktops.
- **Connection log, renaming, system shortcuts** (Alt+Tab, Win) in full screen with Chrome or Edge.
- **One-time help**: someone helps you once, after you approve it on the spot. They only get the screen, and nothing is remembered afterwards.
- **Lost a phone?** Remove it from another device and it is disconnected at once. Your other devices are told whenever a new one is paired.

Everything is encrypted between your two devices with the Noise protocol (X25519, AES-256-GCM, SHA-256). The list of allowed devices lives only on the computer being controlled. There is no recording. A relay can still see IP addresses, connection times and traffic volume, and you must trust the site that serves the web page.

## Try it

There is no public relay and no packaged release yet. You need to build it, and a server with a public address; a domain is optional. Building needs Go 1.26 or later, and the packages listed in `build.sh`.

```sh
# On the server (open TCP 80 and 443, and UDP 3478)
./build.sh relay
hophome relay -domain relay.example.com     # or: hophome relay -ip your-public-address
# when it works, add -install (with sudo) to run it as a service at boot

# On the computer you want to reach: double-click the program, or
./build.sh linux                            # also: windows, mac-arm64, mac-amd64
hophome setup -relay https://relay.example.com
hophome install                             # then scan the QR code
```

HopHome then starts whenever you log in. It runs as your user, without administrator rights, so the computer must be logged in. On a Wayland desktop the system asks once: choose the display, turn on "Allow Remote Interaction" (it is off by default) and click "Share". On a Mac, allow Screen Recording and Accessibility in System Settings → Privacy & Security.

If you cannot connect, run `hophome check`: it checks each step and says what is wrong. Run `hophome -h` for all commands. The interface follows your system language.

## Status

- Linux (X11) hosts work and are covered by automated tests. GNOME 46 on Wayland has also been tested: screen, keyboard and mouse, clipboard, two displays and display scaling. KDE uses the same standard interface but has **not been tried**. Sway, Hyprland and similar desktops offer no interface for remote control.
- Windows hosts are run automatically on GitHub's Windows Server 2025 machines: screen, mouse, keyboard, clipboard, files, terminal, direct connection and starting in the background all work. They have **not been tried on a home Windows 10 or 11 computer**, and sound could not be tested because those machines have no audio device. The lock screen and administrator prompts cannot be controlled.
- macOS 13+ hosts are run automatically on GitHub's macOS 15 (Apple silicon) machines, where the same things and sound work. The permission steps have **not been tried on an ordinary user's Mac**, and the Intel build has only been compiled. The build is not signed by an Apple developer account, so macOS blocks it the first time.
- The web page is run in Chromium, Firefox and WebKit (Safari's engine), and on an emulated phone. Real iPhones, iPads and Android phones have not been tried.
- Signed updates and the signed relay list work in tests, but there is no first release or public list yet.

Licensed under [AGPL-3.0](LICENSE).
