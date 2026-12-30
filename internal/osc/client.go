package osc

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	goosc "github.com/hypebeast/go-osc/osc"
)

// defaultIdleRelease is how long the reply port stays bound after the last
// OSC message. The server is registered globally in most MCP clients, so a
// session that touched Live once must not lock every later session out.
const defaultIdleRelease = 60 * time.Second

// ErrReplyPortInUse reports that another process holds the UDP port AbletonOSC
// replies to. AbletonOSC sends every reply to that one fixed port, so only one
// client per machine can receive them at a time.
var ErrReplyPortInUse = errors.New("AbletonOSC reply port is in use")

// ErrQueryTimeout reports that no matching OSC reply arrived before the query
// timeout elapsed. Callers should match with errors.Is(err, osc.ErrQueryTimeout).
var ErrQueryTimeout = errors.New("no response received to query")

// Option configures NewClient.
type Option func(*clientConfig)

type clientConfig struct {
	localHost string
}

// WithLocalHost overrides the local IP/host bound for UDP replies. When empty
// (the default), loopback remotes bind 127.0.0.1 on udp4 (or ::1 on udp6) and
// non-loopback remotes bind 0.0.0.0 on udp4 (or :: on udp6).
func WithLocalHost(host string) Option {
	return func(cfg *clientConfig) {
		cfg.localHost = strings.TrimSpace(host)
	}
}

type waitItem struct {
	ch         chan []any
	timer      *time.Timer
	echoPrefix []int
}

// Client is a lazy-bound UDP OSC transport for AbletonOSC.
type Client struct {
	remoteAddr   *net.UDPAddr
	localNetwork string
	localAddr    string
	localPort    int
	timeout      time.Duration

	connMu    sync.Mutex
	conn      net.PacketConn
	idleAfter time.Duration
	idleTimer *time.Timer
	lastUsed  time.Time
	holds     int

	mu      sync.Mutex
	pending map[string][]waitItem
}

var _ Transport = (*Client)(nil)

// NewClient prepares a client without touching the network. The reply port is
// bound on first use (see ensureConn), so the MCP server can start even while
// another instance holds the port.
func NewClient(remoteHost string, remotePort int, localPort int, timeout time.Duration, opts ...Option) (*Client, error) {
	if strings.TrimSpace(remoteHost) == "" {
		return nil, errors.New("remoteHost is empty")
	}
	if remotePort <= 0 || remotePort > 65535 {
		return nil, fmt.Errorf("invalid remotePort: %d", remotePort)
	}
	if localPort <= 0 || localPort > 65535 {
		return nil, fmt.Errorf("invalid localPort: %d", localPort)
	}
	if timeout <= 0 {
		timeout = 500 * time.Millisecond
	}

	var cfg clientConfig
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}

	remoteAddr, err := net.ResolveUDPAddr("udp", net.JoinHostPort(remoteHost, strconv.Itoa(remotePort)))
	if err != nil {
		return nil, fmt.Errorf("resolve remote: %w", err)
	}

	localNetwork, localHost := resolveLocalBind(remoteAddr, cfg.localHost)

	return &Client{
		remoteAddr:   remoteAddr,
		localNetwork: localNetwork,
		localAddr:    net.JoinHostPort(localHost, strconv.Itoa(localPort)),
		localPort:    localPort,
		timeout:      timeout,
		idleAfter:    defaultIdleRelease,
		pending:      make(map[string][]waitItem),
	}, nil
}

// resolveLocalBind picks the UDP network and local host to bind for replies.
// Using udp4 explicitly for IPv4 avoids Go/macOS binding IPv6-only on 0.0.0.0
// and missing IPv4 replies from AbletonOSC.
func resolveLocalBind(remoteAddr *net.UDPAddr, explicitHost string) (network, host string) {
	if explicitHost != "" {
		if ip := net.ParseIP(explicitHost); ip != nil {
			if ip.To4() != nil {
				return "udp4", explicitHost
			}
			return "udp6", explicitHost
		}
		return "udp", explicitHost
	}
	if remoteAddr != nil && remoteAddr.IP != nil {
		if remoteAddr.IP.To4() != nil {
			if remoteAddr.IP.IsLoopback() {
				return "udp4", "127.0.0.1"
			}
			return "udp4", "0.0.0.0"
		}
		if remoteAddr.IP.IsLoopback() {
			return "udp6", "::1"
		}
		return "udp6", "::"
	}
	return "udp4", "127.0.0.1"
}

// LocalAddr returns the configured local bind address (host:port).
func (c *Client) LocalAddr() string {
	return c.localAddr
}

// ensureConn binds one UDP socket for both send and receive.
// AbletonOSC always replies to localPort (default 11001); using a single
// socket avoids missed replies when send uses a separate ephemeral port.
func (c *Client) ensureConn() (net.PacketConn, error) {
	c.connMu.Lock()
	defer c.connMu.Unlock()
	c.lastUsed = time.Now()
	if c.conn != nil {
		return c.conn, nil
	}
	conn, err := net.ListenPacket(c.localNetwork, c.localAddr)
	if err != nil {
		if isAddrInUse(err) {
			return nil, fmt.Errorf("%w: UDP %s is held by another process, most likely an ableton-osc-mcp "+
				"started by a different Claude/Cursor session. Close that session (or find the holder with "+
				"`lsof -nP -iUDP:%d`), then call again; this server re-binds on the next call",
				ErrReplyPortInUse, c.localAddr, c.localPort)
		}
		return nil, fmt.Errorf("listen %s: %w", c.localAddr, err)
	}
	c.conn = conn
	go c.readLoop(conn)
	c.idleTimer = time.AfterFunc(c.idleAfter, c.releaseIfIdle)
	return conn, nil
}

// releaseIfIdle frees the reply port once nothing has used it for idleAfter.
// The next Send or Query binds it again.
func (c *Client) releaseIfIdle() {
	c.connMu.Lock()
	defer c.connMu.Unlock()
	if c.conn == nil {
		return
	}
	wait := c.idleAfter - time.Since(c.lastUsed)
	if wait <= 0 && (c.holds > 0 || c.hasPending()) {
		wait = c.idleAfter // a tool is mid-run, or a reply may still be on its way
	}
	if wait > 0 {
		c.idleTimer = time.AfterFunc(wait, c.releaseIfIdle)
		return
	}
	_ = c.conn.Close()
	c.conn = nil
}

func (c *Client) hasPending() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.pending) > 0
}

// isAddrInUse covers both EADDRINUSE (Unix) and WSAEADDRINUSE (Windows, 10048),
// which Go does not fold into one errno.
func isAddrInUse(err error) bool {
	if errors.Is(err, syscall.EADDRINUSE) {
		return true
	}
	var errno syscall.Errno
	return errors.As(err, &errno) && errno == 10048
}

func (c *Client) readLoop(conn net.PacketConn) {
	buf := make([]byte, 65535)
	for {
		n, _, err := conn.ReadFrom(buf)
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return
			}
			log.Printf("AbletonOSC read error: %v", err)
			continue
		}
		packet, err := goosc.ParsePacket(string(buf[:n]))
		if err != nil {
			log.Printf("AbletonOSC parse error: %v", err)
			continue
		}
		c.dispatchPacket(packet)
	}
}

func (c *Client) dispatchPacket(packet goosc.Packet) {
	switch p := packet.(type) {
	case *goosc.Message:
		c.handleMessage(p)
	case *goosc.Bundle:
		for _, msg := range p.Messages {
			c.handleMessage(msg)
		}
		for _, b := range p.Bundles {
			c.dispatchPacket(b)
		}
	}
}

func (c *Client) Close() error {
	c.connMu.Lock()
	defer c.connMu.Unlock()
	if c.idleTimer != nil {
		c.idleTimer.Stop()
	}
	if c.conn == nil {
		return nil
	}
	err := c.conn.Close()
	c.conn = nil
	return err
}

func (c *Client) Send(ctx context.Context, address string, args ...any) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if strings.TrimSpace(address) == "" {
		return errors.New("address is required")
	}
	msg := goosc.NewMessage(address)
	msg.Append(args...)
	data, err := msg.MarshalBinary()
	if err != nil {
		return err
	}
	conn, err := c.ensureConn()
	if err != nil {
		return err
	}
	_, err = conn.WriteTo(data, c.remoteAddr)
	return err
}

func (c *Client) Query(ctx context.Context, address string, args ...any) ([]any, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return nil, fmt.Errorf("%w: %s (%w)", ErrQueryTimeout, address, err)
		}
		return nil, err
	}
	if strings.TrimSpace(address) == "" {
		return nil, errors.New("address is required")
	}

	var (
		timer   *time.Timer
		timerCh <-chan time.Time
	)
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		timer = time.NewTimer(c.timeout)
		timerCh = timer.C
	}

	ch := make(chan []any, 1)
	prefix := expectedEchoPrefix(address, args)

	c.mu.Lock()
	c.pending[address] = append(c.pending[address], waitItem{
		ch:         ch,
		timer:      timer,
		echoPrefix: prefix,
	})
	c.mu.Unlock()

	if err := c.Send(ctx, address, args...); err != nil {
		c.removeWaiter(address, ch)
		return nil, err
	}

	select {
	case res := <-ch:
		return res, nil
	case <-ctx.Done():
		c.removeWaiter(address, ch)
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return nil, fmt.Errorf("%w: %s: %w", ErrQueryTimeout, address, ctx.Err())
		}
		return nil, ctx.Err()
	case <-timerCh:
		c.removeWaiter(address, ch)
		return nil, fmt.Errorf("%w: %s", ErrQueryTimeout, address)
	}
}

func (c *Client) removeWaiter(address string, ch chan []any) {
	c.mu.Lock()
	defer c.mu.Unlock()
	queue := dropFirstWaiter(c.pending[address], ch)
	if len(queue) == 0 {
		delete(c.pending, address)
	} else {
		c.pending[address] = queue
	}
}

func dropFirstWaiter(queue []waitItem, ch chan []any) []waitItem {
	for i, w := range queue {
		if w.ch == ch {
			if queue[i].timer != nil {
				queue[i].timer.Stop()
			}
			return append(queue[:i], queue[i+1:]...)
		}
	}
	return queue
}

func (c *Client) handleMessage(msg *goosc.Message) {
	c.mu.Lock()
	defer c.mu.Unlock()

	queue := c.pending[msg.Address]
	if len(queue) == 0 {
		return
	}

	matchIdx := -1
	for i, w := range queue {
		if matchesEchoPrefix(w.echoPrefix, msg.Arguments) {
			matchIdx = i
			break
		}
	}
	if matchIdx < 0 {
		// Stale reply (e.g. a late UDP packet from a timed-out query for a
		// different track/clip/device index). Drop rather than misroute.
		return
	}

	w := queue[matchIdx]
	queue = append(queue[:matchIdx], queue[matchIdx+1:]...)
	if len(queue) == 0 {
		delete(c.pending, msg.Address)
	} else {
		c.pending[msg.Address] = queue
	}
	if w.timer != nil {
		w.timer.Stop()
	}

	select {
	case w.ch <- msg.Arguments:
	default:
	}
}

// expectedEchoPrefix returns the leading integer index arguments that
// AbletonOSC echoes back in replies for address. Endpoints that do not echo
// leading indices (such as /live/song/get/track_data) return nil.
func expectedEchoPrefix(address string, args []any) []int {
	want := echoPrefixCount(address)
	if want == 0 || len(args) == 0 {
		return nil
	}
	if want > len(args) {
		want = len(args)
	}
	prefix := make([]int, 0, want)
	for i := 0; i < want; i++ {
		n, ok := exactInt(args[i])
		if !ok {
			break
		}
		prefix = append(prefix, n)
	}
	if len(prefix) == 0 {
		return nil
	}
	return prefix
}

func echoPrefixCount(address string) int {
	switch {
	case strings.HasPrefix(address, "/live/device/get/parameter/"),
		strings.HasPrefix(address, "/live/device/set/parameter/"):
		return 3
	case strings.HasPrefix(address, "/live/clip/"),
		strings.HasPrefix(address, "/live/clip_slot/"),
		strings.HasPrefix(address, "/live/device/"):
		return 2
	case address == "/live/track/get/send",
		address == "/live/track/get/send_db",
		address == "/live/track/get/send_for_db":
		return 2
	case strings.HasPrefix(address, "/live/track/"),
		strings.HasPrefix(address, "/live/master/device/"),
		address == "/live/browser/load_at_path":
		return 1
	default:
		return 0
	}
}

// matchesEchoPrefix verifies that any leading integer arguments echoed in a
// reply agree with the waiter's expected index prefix. Non-integer arguments
// (such as error status strings like "invalid_track_index" or "error") do not
// reject the match because patch error replies may omit echoed indices.
func matchesEchoPrefix(expected []int, replyArgs []any) bool {
	for i, want := range expected {
		if i >= len(replyArgs) {
			break
		}
		got, ok := exactInt(replyArgs[i])
		if !ok {
			break
		}
		if got != want {
			return false
		}
	}
	return true
}

func exactInt(v any) (int, bool) {
	switch t := v.(type) {
	case int32:
		return int(t), true
	case int64:
		return int(t), true
	case int:
		return t, true
	default:
		return 0, false
	}
}

// Hold keeps the reply port bound until the returned func is called, however
// quiet the client is in between. The MCP layer wraps every tool call in a
// Hold so a tool that waits out several bars cannot lose the port mid-run.
func (c *Client) Hold() func() {
	c.connMu.Lock()
	c.holds++
	c.connMu.Unlock()

	var once sync.Once
	return func() {
		once.Do(func() {
			c.connMu.Lock()
			c.holds--
			c.lastUsed = time.Now() // the idle window starts when the tool ends
			c.connMu.Unlock()
		})
	}
}
