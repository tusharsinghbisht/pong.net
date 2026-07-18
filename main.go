// Command pong.net is a decentralized, peer-to-peer, terminal-based Pong
// game. Two players connect directly via libp2p: discovered over LAN (mDNS),
// matched over the internet (DHT rendezvous), or connected by address.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	tea "github.com/charmbracelet/bubbletea"

	"pong.net/internal/p2p"
	"pong.net/internal/ui"
)

func main() {
	name := flag.String("name", "", "display name (default: player-<id>)")
	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	host, err := p2p.New(ctx, "")
	if err != nil {
		fmt.Fprintln(os.Stderr, "failed to start p2p node:", err)
		os.Exit(1)
	}
	defer host.Close()

	displayName := *name
	if displayName == "" {
		id := host.ID().String()
		displayName = "player-" + id[len(id)-4:]
	}
	host.Name = displayName

	model := ui.New(ctx, host, displayName)
	p := tea.NewProgram(model, tea.WithAltScreen())
	if _, err := p.Run(); err != nil {
		fmt.Fprintln(os.Stderr, "ui error:", err)
		os.Exit(1)
	}
}
