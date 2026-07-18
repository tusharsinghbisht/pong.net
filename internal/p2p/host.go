// Package p2p provides the decentralized networking layer: a libp2p host
// with LAN (mDNS) and internet (DHT rendezvous) peer discovery, plus
// session establishment for the pong game protocol.
package p2p

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/libp2p/go-libp2p"
	dht "github.com/libp2p/go-libp2p-kad-dht"
	"github.com/libp2p/go-libp2p/core/host"
	"github.com/libp2p/go-libp2p/core/network"
	"github.com/libp2p/go-libp2p/core/peer"
	"github.com/libp2p/go-libp2p/p2p/discovery/mdns"
	routingdisc "github.com/libp2p/go-libp2p/p2p/discovery/routing"
	"github.com/libp2p/go-libp2p/p2p/discovery/util"
	ma "github.com/multiformats/go-multiaddr"

	"pong.net/internal/proto"
)

const (
	// ProtocolID identifies the pong game stream protocol.
	ProtocolID = "/pong.net/game/1.0.0"
	// MDNSService is the mDNS service tag used for LAN discovery.
	MDNSService = "pong.net-mdns"
	// QuickMatchRoom is the shared rendezvous namespace for quick match.
	QuickMatchRoom = "pong.net/lobby/v1"
	// roomPrefix namespaces private room rendezvous points.
	roomPrefix = "pong.net/room/v1/"

	handshakeTimeout = 15 * time.Second
)

// RoomEvent reports progress while searching a rendezvous room.
type RoomEvent struct {
	Status string         // human-readable progress update
	Peer   *peer.AddrInfo // set when an opponent is found
	Err    error          // fatal error, channel closes afterwards
}

// Host is a decentralized pong node.
type Host struct {
	H    host.Host
	Name string

	peerCh   chan peer.AddrInfo
	incoming chan *Session

	dhtMu sync.Mutex
	dht   *dht.IpfsDHT

	mdnsSvc   mdns.Service
	closeOnce sync.Once
}

// New creates and starts a pong node. mDNS failure is non-fatal (LAN
// discovery is simply unavailable).
func New(ctx context.Context, name string) (*Host, error) {
	h, err := libp2p.New()
	if err != nil {
		return nil, fmt.Errorf("p2p: create host: %w", err)
	}
	ph := &Host{
		H:        h,
		Name:     name,
		peerCh:   make(chan peer.AddrInfo, 32),
		incoming: make(chan *Session, 4),
	}
	h.SetStreamHandler(ProtocolID, ph.handleStream)

	svc := mdns.NewMdnsService(h, MDNSService, &mdnsNotifee{ch: ph.peerCh, self: h.ID()})
	if err := svc.Start(); err == nil {
		ph.mdnsSvc = svc
	}
	// mDNS failure is non-fatal: continue without LAN discovery.
	return ph, nil
}

// PeerEvents delivers LAN peers discovered via mDNS.
func (ph *Host) PeerEvents() <-chan peer.AddrInfo { return ph.peerCh }

// Incoming delivers sessions initiated by remote peers.
func (ph *Host) Incoming() <-chan *Session { return ph.incoming }

// ID returns the node's peer ID.
func (ph *Host) ID() peer.ID { return ph.H.ID() }

// Addrs returns the node's full listen multiaddrs (including /p2p/ suffix),
// shortest first, excluding unstable webtransport addresses.
func (ph *Host) Addrs() []string {
	var out []string
	for _, a := range ph.H.Addrs() {
		s := a.String()
		if strings.Contains(s, "certhash") || strings.Contains(s, "webtransport") {
			continue
		}
		out = append(out, s+"/p2p/"+ph.H.ID().String())
	}
	sort.SliceStable(out, func(i, j int) bool { return len(out[i]) < len(out[j]) })
	return out
}

// Connect dials a peer from a full multiaddr string (…/p2p/<peerID>) and
// opens a game session. The dialer is the game host.
func (ph *Host) Connect(ctx context.Context, addrStr string) (*Session, error) {
	maddr, err := ma.NewMultiaddr(addrStr)
	if err != nil {
		return nil, fmt.Errorf("p2p: invalid multiaddr: %w", err)
	}
	info, err := peer.AddrInfoFromP2pAddr(maddr)
	if err != nil {
		return nil, fmt.Errorf("p2p: missing /p2p/ peer id: %w", err)
	}
	return ph.ConnectPeer(ctx, *info)
}

// ConnectPeer dials a discovered peer and opens a game session.
func (ph *Host) ConnectPeer(ctx context.Context, info peer.AddrInfo) (*Session, error) {
	if err := ph.H.Connect(ctx, info); err != nil {
		return nil, fmt.Errorf("p2p: connect: %w", err)
	}
	return ph.OpenSession(ctx, info.ID)
}

// OpenSession opens a game stream to an already-connected peer.
func (ph *Host) OpenSession(ctx context.Context, id peer.ID) (*Session, error) {
	st, err := ph.H.NewStream(ctx, id, ProtocolID)
	if err != nil {
		return nil, fmt.Errorf("p2p: open stream: %w", err)
	}
	sess, err := handshakeOutbound(st, ph.Name)
	if err != nil {
		st.Close()
		return nil, err
	}
	return sess, nil
}

// JoinRoom advertises our presence on a DHT rendezvous point and searches
// for an opponent. The returned channel streams progress events and the
// first peer found. Cancel ctx to leave the room.
func (ph *Host) JoinRoom(ctx context.Context, code string) <-chan RoomEvent {
	out := make(chan RoomEvent, 8)
	go func() {
		defer close(out)
		send := func(ev RoomEvent) bool {
			select {
			case out <- ev:
				return true
			case <-ctx.Done():
				return false
			}
		}

		if !send(RoomEvent{Status: "connecting to the distributed hash table…"}) {
			return
		}
		d, err := ph.ensureDHT(ctx)
		if err != nil {
			send(RoomEvent{Err: err})
			return
		}
		if !send(RoomEvent{Status: "bootstrapping DHT…"}) {
			return
		}
		if err := d.Bootstrap(ctx); err != nil {
			send(RoomEvent{Err: fmt.Errorf("p2p: dht bootstrap: %w", err)})
			return
		}

		ns := roomPrefix + code
		if code == "" {
			ns = QuickMatchRoom
		}
		rd := routingdisc.NewRoutingDiscovery(d)

		// Continuously advertise our presence (self-refreshing goroutine).
		util.Advertise(ctx, rd, ns)

		if !send(RoomEvent{Status: "searching for an opponent…"}) {
			return
		}
		for {
			ch, err := rd.FindPeers(ctx, ns)
			if err != nil {
				if ctx.Err() != nil {
					return
				}
				send(RoomEvent{Err: fmt.Errorf("p2p: find peers: %w", err)})
				return
			}
			found := false
			for p := range ch {
				if p.ID == ph.H.ID() || p.ID == "" || len(p.Addrs) == 0 {
					continue
				}
				p := p
				send(RoomEvent{Status: "opponent found", Peer: &p})
				found = true
				break
			}
			if found || ctx.Err() != nil {
				return
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(3 * time.Second):
			}
		}
	}()
	return out
}

func (ph *Host) ensureDHT(ctx context.Context) (*dht.IpfsDHT, error) {
	ph.dhtMu.Lock()
	defer ph.dhtMu.Unlock()
	if ph.dht != nil {
		return ph.dht, nil
	}
	d, err := dht.New(ctx, ph.H)
	if err != nil {
		return nil, fmt.Errorf("p2p: dht: %w", err)
	}
	ph.dht = d
	return d, nil
}

// Close shuts the node down.
func (ph *Host) Close() error {
	ph.closeOnce.Do(func() {
		if ph.mdnsSvc != nil {
			ph.mdnsSvc.Close()
		}
		ph.dhtMu.Lock()
		if ph.dht != nil {
			ph.dht.Close()
		}
		ph.dhtMu.Unlock()
		ph.H.Close()
	})
	return nil
}

// handleStream processes an inbound game stream: handshake, then hand the
// session to the UI (or reject if nobody is listening).
func (ph *Host) handleStream(st network.Stream) {
	sess, err := handshakeInbound(st, ph.Name)
	if err != nil {
		st.Close()
		return
	}
	select {
	case ph.incoming <- sess:
	default:
		sess.Send(proto.Msg{Type: proto.TypeEvent, Event: proto.EvBusy})
		sess.Close()
	}
}

// handshakeOutbound performs the dialer-side hello exchange.
func handshakeOutbound(st network.Stream, name string) (*Session, error) {
	st.SetDeadline(time.Now().Add(handshakeTimeout))
	defer st.SetDeadline(time.Time{})

	if err := proto.Write(st, proto.Msg{Type: proto.TypeHello, Name: name}); err != nil {
		return nil, fmt.Errorf("p2p: send hello: %w", err)
	}
	m, err := proto.Read(st)
	if err != nil {
		return nil, fmt.Errorf("p2p: read hello: %w", err)
	}
	if m.Type == proto.TypeEvent && m.Event == proto.EvBusy {
		return nil, errors.New("p2p: peer is busy in another game")
	}
	if m.Type != proto.TypeHello {
		return nil, fmt.Errorf("p2p: unexpected message %q", m.Type)
	}
	return newSession(st, m.Name), nil
}

// handshakeInbound performs the listener-side hello exchange.
func handshakeInbound(st network.Stream, name string) (*Session, error) {
	st.SetDeadline(time.Now().Add(handshakeTimeout))
	defer st.SetDeadline(time.Time{})

	m, err := proto.Read(st)
	if err != nil {
		return nil, fmt.Errorf("p2p: read hello: %w", err)
	}
	if m.Type != proto.TypeHello {
		return nil, fmt.Errorf("p2p: unexpected message %q", m.Type)
	}
	if err := proto.Write(st, proto.Msg{Type: proto.TypeHello, Name: name}); err != nil {
		return nil, fmt.Errorf("p2p: send hello: %w", err)
	}
	return newSession(st, m.Name), nil
}

// mdnsNotifee forwards mDNS discoveries to the host's peer channel.
type mdnsNotifee struct {
	ch   chan<- peer.AddrInfo
	self peer.ID
}

func (n *mdnsNotifee) HandlePeerFound(info peer.AddrInfo) {
	if info.ID == n.self || info.ID == "" {
		return
	}
	select {
	case n.ch <- info:
	default:
	}
}
