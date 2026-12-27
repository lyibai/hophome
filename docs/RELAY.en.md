# Share a relay

[中文](RELAY.md)

Some people cannot connect directly, or only slowly. Your server can carry their traffic part of the way. You cannot see or decrypt it.

## Before you start

- It uses your traffic and bandwidth, within the limits below.
- You will see the IP addresses of connecting devices, and they will know your server's address.
- Check that your provider and local law allow it. **If the server is in mainland China, please do not share until the legal position is confirmed.**
- Ordinary computers never relay for strangers. Only a server where you run `hophome relay` and agree to share does.

## Run it

```sh
hophome relay -domain relay.example.com -share yes -owner "Your name" -region Sydney
```

Without `-share`, the first run in a terminal explains this and asks; pressing Enter means yes. When started by a script or service it does not ask and does not share, so say `-share yes` explicitly. Turn it off at any time with `-share no`.

### Start at boot

On a Linux server with systemd, `-install` sets it up as a service:

```sh
sudo ./hophome relay -install -domain relay.example.com -share yes -owner "Your name" -region Sydney
```

It runs as its own `hophome-relay` user, not root, and can write only to `/var/lib/hophome-relay`. Certificates and keys are there; back up `relay.json`. To change options, edit the whole command and run it again.

```sh
journalctl -u hophome-relay -e          # log
sudo hophome-relay relay uninstall      # remove; certificates and keys stay
```

## Limits

These defaults are provisional until there is trial data.

| Option | Default | Limits |
|---|---|---|
| `-mbps` | 33 | each session and direction, Mbit/s |
| `-total` | 100 | total for others, Mbit/s |
| `-month` | 500 | monthly traffic for others, GB; stops until next month when used up |
| `-hours` | all day | share only in some hours, for example `1-7`, server time |
| `-sessions` | 200 | sessions relayed at once |
| `-each` | 8 | sessions at once per computer and per source |
| `-per-ip` | 32 | connections at once per source |

During its first hour, a computer the relay has not seen before gets at most 6 sessions, and new computers together get at most half of the total. This stops someone from taking every slot by changing identity. The number is provisional.

## Working with another relay

A shared relay on the list can pass traffic to another relay on the same list, so that you connect to one near you and it reaches one near the computer. It only connects to relays on the list. Both see ciphertext only; the second one sees the first relay's address instead of yours. The traffic counts once on each.

## Your own computers come first

On your relay, your computers are exempt from the total, monthly and hourly limits. On other contributors' relays they go ahead of non-contributors when it is busy. Issue each computer a credential:

```sh
hophome id                        # on the computer: prints its ID
hophome relay vouch <ID>          # on the relay; with sudo if it is a service, otherwise in the directory it runs in
hophome setup -vouch <credential> # back on the computer
```

Add `-private` to keep the relay to yourself.

## The public list

It is not open yet. When it is: add the entry your relay prints at startup to [`relays/entries.json`](../relays/entries.json) in a pull request. The pull request is checked automatically, then maintainers review it, sign and publish the list. Relays that break the rules are listed with the reason in [`relays/removed.json`](../relays/removed.json) and cannot be added again until it is resolved. Lists expire and are signed again. No computer relies only on relays from one owner.

You can also run a list of your own; see [MAINTAIN.md](MAINTAIN.md) (Chinese). People then use `hophome setup -list https://list.example.com/list.json#publickey -page https://list.example.com`.
