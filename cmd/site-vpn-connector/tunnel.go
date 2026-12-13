package main

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"errors"
	"io"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

type vpnSession struct {
	cancel     context.CancelFunc
	done       <-chan error
	generation uint64
	started    time.Time
	relay      context.CancelFunc
}

func (c *connector) start(ctx context.Context, value credential, key *ecdsa.PrivateKey, generation uint64) (*vpnSession, error) {
	profile, err := vpnProfile(value, key)
	if err != nil {
		return nil, err
	}
	if err := writePrivate(c.directory, profileName, profile); err != nil {
		return nil, err
	}
	management := filepath.Join(c.directory, "management.sock")
	if err := os.Remove(management); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	processCtx, cancel := context.WithCancel(ctx)
	process := exec.CommandContext(processCtx, "openvpn", "--config", filepath.Join(c.directory, profileName),
		"--tmp-dir", c.directory, "--management", management, "unix")
	process.Stdout, process.Stderr = os.Stderr, os.Stderr
	process.Cancel = func() error { return process.Process.Signal(syscall.SIGTERM) }
	process.WaitDelay = 4 * time.Second
	if err := process.Start(); err != nil {
		cancel()
		return nil, err
	}
	done := make(chan error, 1)
	go func() { done <- process.Wait() }()
	return &vpnSession{cancel: cancel, done: done, generation: generation, started: time.Now()}, nil
}

func (s *vpnSession) closeRelay() {
	if s.relay != nil {
		s.relay()
		s.relay = nil
	}
}

func (s *vpnSession) stop() {
	s.closeRelay()
	s.cancel()
	<-s.done
}

func (c *connector) setConnectivity(generation uint64, running, connected bool, problem string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if generation == c.generation {
		c.running, c.connected, c.problem = running, connected, problem
	}
}

func (c *connector) supervise(ctx context.Context) {
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	var current *vpnSession
	defer func() {
		if current != nil {
			current.stop()
		}
	}()
	var retry time.Time
	nextRenew := time.Now()
	for {
		value, key, generation := c.snapshot()
		now := time.Now()
		if c.appliedStatus().Enabled && key != nil && now.After(nextRenew) && time.Until(value.ExpiresAt) < 14*24*time.Hour {
			nextRenew = now.Add(time.Minute)
			go c.renew(ctx)
		}
		if current != nil && (current.generation != generation || !now.Before(value.ExpiresAt)) {
			current.stop()
			current = nil
			retry = time.Time{}
		}
		if current != nil {
			select {
			case <-current.done:
				current.closeRelay()
				current.cancel()
				current = nil
				retry = now.Add(5 * time.Second)
				c.setConnectivity(generation, false, false, "vpn_process_failed")
			default:
			}
		}
		if c.appliedStatus().Enabled && current == nil && key != nil && now.Before(value.ExpiresAt) && now.After(retry) {
			var err error
			current, err = c.start(ctx, value, key, generation)
			if err != nil {
				retry = now.Add(5 * time.Second)
				c.setConnectivity(generation, false, false, "vpn_process_failed")
			}
		}
		if current != nil {
			problem := ""
			ready := c.tunnelConnected(value.TunnelAddress)
			if !ready {
				current.closeRelay()
				if now.Sub(current.started) > 30*time.Second {
					problem = "tunnel_unavailable"
				}
			} else if c.target != "" && current.relay == nil {
				var err error
				current.relay, err = relay(ctx, net.JoinHostPort(value.TunnelAddress, c.port), c.target)
				if err != nil {
					problem = "relay_unavailable"
				}
			}
			c.setConnectivity(generation, true, ready, problem)
		}
		select {
		case <-ctx.Done():
			return
		case change := <-c.enable:
			problem := c.applyEnabled(&current, change.enabled)
			retry = time.Time{}
			change.result <- problem
		case result := <-c.remove:
			problem := c.removeCredentials(&current)
			if current == nil {
				retry = time.Time{}
				nextRenew = time.Now()
			}
			result <- problem
		case <-c.wake:
		case <-ticker.C:
		}
	}
}

// Called only by the supervisor, which owns the current process and relay.
func (c *connector) applyEnabled(current **vpnSession, enabled bool) string {
	raw := []byte("false")
	if enabled {
		raw = []byte("true")
	}
	if err := writePrivate(c.directory, "enabled.json", raw); err != nil {
		return "storage_error"
	}
	if !enabled && *current != nil {
		(*current).stop()
		*current = nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.disabled = !enabled
	c.generation++
	c.running, c.connected, c.problem = false, false, ""
	return ""
}

// The supervisor owns the session and profile, so teardown cannot race with a
// process launch. Removing the saved credential first prevents a restart from
// reconnecting if shutdown or credential cleanup is interrupted.
func (c *connector) removeCredentials(current **vpnSession) string {
	if err := os.Remove(filepath.Join(c.directory, credentialName)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return "storage_error"
	}
	if *current != nil {
		(*current).stop()
		*current = nil
	}
	problem := ""
	for _, name := range []string{profileName, privateKeyName} {
		if err := os.Remove(filepath.Join(c.directory, name)); err != nil && !errors.Is(err, os.ErrNotExist) {
			problem = "storage_error"
		}
	}
	if err := syncDirectory(c.directory); err != nil {
		problem = "storage_error"
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	c.credential, c.key = credential{}, nil
	c.generation++
	c.running, c.connected, c.problem, c.renewProblem = false, false, problem, ""
	return problem
}

func (c *connector) tunnelConnected(address string) bool {
	c.management.Lock()
	defer c.management.Unlock()
	return managementConnected(filepath.Join(c.directory, "management.sock"), address) && ownsTunnelAddress(address)
}

func managementConnected(socket, address string) bool {
	conn, err := net.DialTimeout("unix", socket, time.Second)
	if err != nil {
		return false
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(time.Second))
	if _, err := io.WriteString(conn, "state\n"); err != nil {
		return false
	}
	reader := bufio.NewScanner(conn)
	last := false
	for reader.Scan() {
		line := reader.Text()
		if line == "END" {
			return last
		}
		if strings.HasPrefix(line, ">") {
			continue
		}
		fields := strings.Split(line, ",")
		if len(fields) >= 4 {
			last = fields[1] == "CONNECTED" && fields[2] == "SUCCESS" && fields[3] == address
		}
	}
	return false
}

func ownsTunnelAddress(address string) bool {
	device, err := net.InterfaceByName(tunnelDevice)
	if err != nil || device.Flags&net.FlagUp == 0 {
		return false
	}
	addresses, err := device.Addrs()
	if err != nil {
		return false
	}
	for _, value := range addresses {
		if prefix, err := netip.ParsePrefix(value.String()); err == nil && prefix.Addr().String() == address {
			return true
		}
	}
	return false
}

func relay(ctx context.Context, address, target string) (context.CancelFunc, error) {
	listener, err := net.Listen("tcp", address)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(ctx)
	context.AfterFunc(ctx, func() { listener.Close() })
	go acceptRelay(ctx, listener.(*net.TCPListener), target)
	return cancel, nil
}

func acceptRelay(ctx context.Context, listener *net.TCPListener, target string) {
	connections := make(chan struct{}, 128)
	for {
		client, err := listener.AcceptTCP()
		if err != nil {
			return
		}
		select {
		case connections <- struct{}{}:
			go func() {
				defer func() { <-connections }()
				forward(ctx, client, target)
			}()
		default:
			client.Close()
		}
	}
}

func forward(ctx context.Context, client *net.TCPConn, target string) {
	defer client.Close()
	upstream, err := (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, "tcp", target)
	if err != nil {
		return
	}
	defer upstream.Close()
	server := upstream.(*net.TCPConn)
	stop := context.AfterFunc(ctx, func() { client.Close(); server.Close() })
	defer stop()
	done := make(chan struct{})
	go func() {
		_, _ = io.Copy(server, client)
		_ = server.CloseWrite()
		close(done)
	}()
	_, _ = io.Copy(client, server)
	_ = client.CloseWrite()
	<-done
}
