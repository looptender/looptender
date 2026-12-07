package main

import (
	"context"
	"net"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/remote"
	"tailscale.com/net/netns"
	"tailscale.com/tailcfg"
	"tailscale.com/tsnet"
	"tailscale.com/tstest/integration"
	"tailscale.com/tstest/integration/testcontrol"
	"tailscale.com/types/logger"
)

func TestRemoteNodeAgainstTestControl(t *testing.T) {
	if testing.Short() {
		t.Skip("starts in-process tailnet nodes")
	}
	for _, kv := range os.Environ() {
		if strings.HasPrefix(kv, "TS_") {
			t.Skip("a TS_ variable is set in this environment")
		}
	}
	netns.SetEnabled(false)
	t.Cleanup(func() { netns.SetEnabled(true) })
	derp := integration.RunDERPAndSTUN(t, logger.Discard, "127.0.0.1")
	control := &testcontrol.Server{DERPMap: derp, DNSConfig: &tailcfg.DNSConfig{Proxied: true}, MagicDNSDomain: "example-tailnet.ts.net", Logf: logger.Discard}
	control.HTTPTestServer = httptest.NewUnstartedServer(control)
	control.HTTPTestServer.Start()
	t.Cleanup(control.HTTPTestServer.Close)
	prev := remoteControlURL
	remoteControlURL = control.HTTPTestServer.URL
	t.Cleanup(func() { remoteControlURL = prev })

	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	dir := t.TempDir()
	var states []string
	node, err := startRemoteNode(ctx, dir, "", func(s nodeStatus) { states = append(states, s.State) })
	if err != nil {
		t.Fatal(err)
	}
	defer node.Close()
	if !strings.HasSuffix(node.Host(), ".example-tailnet.ts.net") || !strings.HasPrefix(node.Host(), "looptender") {
		t.Fatalf("node name %q", node.Host())
	}
	fi, err := os.Stat(filepath.Join(dir, remote.NodeDir, "tailscaled.state"))
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("node state %v %v", fi, err)
	}

	phone := &tsnet.Server{Dir: filepath.Join(t.TempDir(), "phone"), ControlURL: control.HTTPTestServer.URL, Hostname: "example-phone", Logf: logger.Discard, UserLogf: logger.Discard, Ephemeral: true}
	defer phone.Close()
	if _, err := phone.Up(ctx); err != nil {
		t.Fatal(err)
	}
	ip4, _ := phone.TailscaleIPs()
	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = net.JoinHostPort(ip4.String(), "40000")
	peer, err := node.Peer(r)
	if err != nil || peer.Login == "" || peer.Node != "example-phone" || peer.Tagged {
		t.Fatalf("WhoIs peer %+v %v", peer, err)
	}
	r.RemoteAddr = "127.0.0.1:40000"
	if _, err := node.Peer(r); err == nil {
		t.Fatal("a loopback address was attributed to a tailnet login")
	}
	if owner := remoteOwnerLogin(ctx, node); owner == "" {
		t.Fatal("no owner login")
	}

	node.Close()
	if err := forgetRemoteNode(ctx, dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, remote.NodeDir)); !os.IsNotExist(err) {
		t.Fatalf("node state left after forget: %v", err)
	}
}

func TestRemoteNodeRefusesTSEnvironment(t *testing.T) {
	t.Setenv("TS_AUTHKEY", "tskey-example")
	if _, err := startRemoteNode(context.Background(), t.TempDir(), "", func(nodeStatus) {}); err != errRemoteTSEnv {
		t.Fatalf("started with TS_AUTHKEY set: %v", err)
	}
}
