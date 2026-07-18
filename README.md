# pong.net

A **decentralized, peer-to-peer, terminal-based Pong game** written in Go.
Two players connect directly to each other — there is no game server, no
matchmaking server, no central anything. Just two terminals and the libp2p
network stack.

<sub>Made with kimi-k3</sub>

```
 ██████╗  ██████╗ ███╗   ██╗ ██████╗     ███╗   ██╗███████╗████████╗
 ██╔══██╗██╔═══██╗████╗  ██║██╔════╝     ████╗  ██║██╔════╝╚══██╔══╝
 ██████╔╝██║   ██║██╔██╗ ██║██║  ███╗    ██╔██╗ ██║█████╗     ██║
 ██╔═══╝ ██║   ██║██║╚██╗██║██║   ██║    ██║╚██╗██║██╔══╝     ██║
 ██║     ╚██████╔╝██║ ╚████║╚██████╔╝    ██║ ╚████║███████╗   ██║
 ╚═╝      ╚═════╝ ╚═╝  ╚═══╝ ╚═════╝     ╚═╝  ╚═══╝╚══════╝   ╚═╝
```

![pong.net screenshot](./public/image.png)

## Features

- **Fully decentralized connectivity** powered by [libp2p](https://libp2p.io):
  - **LAN Lobby** — automatic peer discovery over mDNS; see other players on
    your local network and challenge them.
  - **Quick Match** — join a global DHT rendezvous and get paired with the
    next stranger looking for a game.
  - **Private Room** — both players type the same secret room code and meet
    at a Kademlia DHT rendezvous point. No accounts, no servers.
  - **Direct Connect** — paste a peer's multiaddr
    (`/ip4/…/tcp/…/p2p/…`) to connect by hand.
- **Polished terminal UI** (bubbletea + lipgloss): animated menu, lobby
  screens, colored field, live score header with ping display.
- **Real-time gameplay** at 30 ticks/second: momentum-based paddles,
  angle-dependent paddle bounces, ball acceleration per hit, serve
  countdown, first to 5 wins.
- **In-game extras**: text chat (Tab), pause/resume (p), rematch
  handshake (r), graceful quit notices, busy rejection when a peer is
  already playing.
- **Responsive netcode**: the dialer hosts an authoritative simulation;
  the guest renders snapshots but predicts its own paddle locally for
  zero-latency feel.

## Requirements

- Go **1.26+** (only for building; prebuilt binaries have no requirements)
- A terminal with Unicode and 24-bit color support (Windows Terminal,
  iTerm2, kitty, alacritty, etc.), at least **80×25**

## Build & Run

```sh
git clone <this repo>
cd pong.net
go build -o pong.net.exe .   # or: go build -o pong.net .
./pong.net.exe               # add -name <nick> to set your display name
```

For a quick local test, start two instances on the same machine and use
**LAN Lobby** on one of them (or **Direct Connect** with the address shown
on the other instance's Direct Connect screen).

## How to Play

### Find an opponent

| Mode           | When to use                                         | How it works |
|----------------|-----------------------------------------------------|--------------|
| Quick Match    | You want a random internet opponent, right now      | Both peers meet at a shared DHT rendezvous (`pong.net/lobby/v1`). |
| Private Room   | You want to play a specific friend over the internet| Both enter the same room code; the DHT introduces you. |
| LAN Lobby      | You're on the same network (office, home, LAN party)| mDNS auto-discovery; pick a peer and press Enter. |
| Direct Connect | Nothing else works, or you want full control        | Paste your friend's full multiaddr; yours are listed on screen. |

In every online mode the peer with the lexicographically smaller peer ID
dials and hosts the authoritative game — roles are deterministic, no
coordination server needed.

### Controls

| Key            | Action                        |
|----------------|-------------------------------|
| `↑` / `w` / `k`| Move paddle up                |
| `↓` / `s` / `j`| Move paddle down              |
| `Tab`          | Open/close chat input         |
| `p`            | Pause / resume                |
| `r`            | Rematch (on the game-over screen) |
| `q` / `Esc`    | Quit to menu                  |
| `Ctrl+C`       | Exit                          |

First player to **5** points wins. The ball gains speed on every paddle
hit, and where it strikes your paddle controls the return angle.

## Architecture

```
main.go                  entrypoint: flags, node startup, TUI bootstrap
internal/game/           pure game simulation (no I/O): physics, scoring
internal/proto/          wire protocol: length-prefixed JSON messages
internal/p2p/            libp2p host, mDNS + DHT discovery, sessions, handshake
internal/ui/             bubbletea screens: menu, lobbies, game view, chat
```

### Netcode model

1. Two peers establish a libp2p stream (`/pong.net/game/1.0.0`) and
   exchange `hello` handshakes with their display names.
2. The dialing peer becomes the **host**: it steps the simulation at
   30 TPS and broadcasts a full state snapshot every tick.
3. The **guest** sends its absolute paddle position every tick and
   renders incoming snapshots, overriding its own paddle with a local
   prediction so input feels instantaneous.
4. Chat, pause, rematch, quit and latency probes (ping/pong with
   nanosecond timestamps) ride the same stream as control messages.

## Testing

```sh
go test ./...
```

The suite covers physics unit tests, protocol round-trips, real libp2p
loopback sessions, and a full end-to-end match that drives both players'
UIs over a genuine network connection (state sync, input, chat, pause,
rematch, quit, busy rejection).

## Troubleshooting

- **Online modes can't find each other** — the DHT requires outbound
  internet access. Strict NATs/firewalls may prevent direct connections
  (relay/hole-punching is not enabled); fall back to LAN Lobby or Direct
  Connect with port forwarding.
- **Firewall prompt on first run** — allow it; the node listens for
  inbound peer connections on random TCP/UDP ports.
- **UI looks broken** — make sure your terminal is at least 80×25 and
  supports Unicode/ANSI colors (use Windows Terminal on Windows, not the
  legacy conhost).
