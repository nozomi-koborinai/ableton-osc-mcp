package osc

import (
	"context"
	"errors"
	"net"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	goosc "github.com/hypebeast/go-osc/osc"
)

// occupyUDPPort binds a loopback UDP port the way another ableton-osc-mcp
// instance would, and returns the port with a func that frees it.
func occupyUDPPort(t *testing.T) (int, func()) {
	t.Helper()
	conn, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("occupy port: %v", err)
	}
	port := conn.LocalAddr().(*net.UDPAddr).Port
	return port, func() { _ = conn.Close() }
}

// startFakeAbletonOSC answers every OSC message with the same address and a
// single "ok" argument, sent back to the sender's socket. That matches what
// this client sees from AbletonOSC, because it sends from its reply port.
func startFakeAbletonOSC(t *testing.T) int {
	t.Helper()
	return startCustomFakeOSC(t, func(msg *goosc.Message, send func(reply *goosc.Message)) {
		reply := goosc.NewMessage(msg.Address)
		reply.Append("ok")
		send(reply)
	})
}

func startCustomFakeOSC(t *testing.T, handler func(msg *goosc.Message, send func(reply *goosc.Message))) int {
	t.Helper()
	conn, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("start fake AbletonOSC: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })

	go func() {
		buf := make([]byte, 65535)
		for {
			n, from, err := conn.ReadFrom(buf)
			if err != nil {
				return
			}
			packet, err := goosc.ParsePacket(string(buf[:n]))
			if err != nil {
				continue
			}
			msg, ok := packet.(*goosc.Message)
			if !ok {
				continue
			}
			handler(msg, func(reply *goosc.Message) {
				data, err := reply.MarshalBinary()
				if err != nil {
					return
				}
				_, _ = conn.WriteTo(data, from)
			})
		}
	}()
	return conn.LocalAddr().(*net.UDPAddr).Port
}

// freeUDPPort returns a loopback UDP port number that nothing holds right now.
func freeUDPPort(t *testing.T) int {
	t.Helper()
	port, free := occupyUDPPort(t)
	free()
	return port
}

// canBind reports whether another process could take the port at this moment.
func canBind(port int) bool {
	conn, err := net.ListenPacket("udp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

func waitUntilBindable(t *testing.T, port int, within time.Duration) {
	t.Helper()
	deadline := time.Now().Add(within)
	for !canBind(port) {
		if time.Now().After(deadline) {
			t.Fatalf("reply port %d was still held after %v", port, within)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestNewClientValidationAndLocalBind(t *testing.T) {
	if _, err := NewClient("", 11000, 11001, time.Second); err == nil {
		t.Fatal("expected error for empty remoteHost")
	}
	if _, err := NewClient("127.0.0.1", 0, 11001, time.Second); err == nil {
		t.Fatal("expected error for invalid remotePort")
	}
	if _, err := NewClient("127.0.0.1", 11000, 70000, time.Second); err == nil {
		t.Fatal("expected error for invalid localPort")
	}

	// Loopback remote binds IPv4 loopback on udp4.
	loopback, err := NewClient("127.0.0.1", 11000, 11001, 0)
	if err != nil {
		t.Fatalf("NewClient loopback: %v", err)
	}
	if loopback.localNetwork != "udp4" || loopback.LocalAddr() != "127.0.0.1:11001" {
		t.Errorf("loopback bind = (%s, %s), want (udp4, 127.0.0.1:11001)", loopback.localNetwork, loopback.LocalAddr())
	}

	// Non-loopback IPv4 remote binds 0.0.0.0 on udp4 so remote replies can arrive.
	remote, err := NewClient("192.168.1.50", 11000, 11001, time.Second)
	if err != nil {
		t.Fatalf("NewClient remote: %v", err)
	}
	if remote.localNetwork != "udp4" || remote.LocalAddr() != "0.0.0.0:11001" {
		t.Errorf("remote bind = (%s, %s), want (udp4, 0.0.0.0:11001)", remote.localNetwork, remote.LocalAddr())
	}

	// Explicit WithLocalHost overrides automatic bind selection.
	custom, err := NewClient("127.0.0.1", 11000, 11001, time.Second, WithLocalHost("0.0.0.0"))
	if err != nil {
		t.Fatalf("NewClient custom local host: %v", err)
	}
	if custom.localNetwork != "udp4" || custom.LocalAddr() != "0.0.0.0:11001" {
		t.Errorf("custom bind = (%s, %s), want (udp4, 0.0.0.0:11001)", custom.localNetwork, custom.LocalAddr())
	}
}

func TestNewClientStartsWhileReplyPortIsBusy(t *testing.T) {
	port, free := occupyUDPPort(t)
	defer free()

	c, err := NewClient("127.0.0.1", 11000, port, 100*time.Millisecond)
	if err != nil {
		t.Fatalf("NewClient failed while reply port %d is held elsewhere: %v", port, err)
	}
	defer func() { _ = c.Close() }()
}

func TestQueryExplainsBusyReplyPort(t *testing.T) {
	port, free := occupyUDPPort(t)
	defer free()

	c, err := NewClient("127.0.0.1", 11000, port, 100*time.Millisecond)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	defer func() { _ = c.Close() }()

	_, err = c.Query(context.Background(), "/live/test")
	if !errors.Is(err, ErrReplyPortInUse) {
		t.Fatalf("Query error = %v, want ErrReplyPortInUse", err)
	}
	// The agent relays this text to a person, so it has to say which port.
	if !strings.Contains(err.Error(), strconv.Itoa(port)) {
		t.Errorf("error does not name the busy port %d: %v", port, err)
	}
}

func TestQueryRecoversOnceReplyPortIsFree(t *testing.T) {
	serverPort := startFakeAbletonOSC(t)
	port, free := occupyUDPPort(t)

	c, err := NewClient("127.0.0.1", serverPort, port, 500*time.Millisecond)
	if err != nil {
		free()
		t.Fatalf("NewClient: %v", err)
	}
	defer func() { _ = c.Close() }()

	if _, err := c.Query(context.Background(), "/live/test"); !errors.Is(err, ErrReplyPortInUse) {
		free()
		t.Fatalf("Query while busy = %v, want ErrReplyPortInUse", err)
	}

	free() // the other session ends

	res, err := c.Query(context.Background(), "/live/test")
	if err != nil {
		t.Fatalf("Query after the port was freed: %v", err)
	}
	if len(res) != 1 || res[0] != "ok" {
		t.Errorf("Query result = %v, want [ok]", res)
	}
}

func TestQueryReturnsErrQueryTimeout(t *testing.T) {
	// Server that ignores all queries.
	serverPort := startCustomFakeOSC(t, func(*goosc.Message, func(*goosc.Message)) {})
	port := freeUDPPort(t)

	c, err := NewClient("127.0.0.1", serverPort, port, 50*time.Millisecond)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	defer func() { _ = c.Close() }()

	_, err = c.Query(context.Background(), "/live/song/get/tempo")
	if !errors.Is(err, ErrQueryTimeout) {
		t.Fatalf("Query error = %v, want errors.Is(_, ErrQueryTimeout)", err)
	}
	if !strings.Contains(err.Error(), "/live/song/get/tempo") {
		t.Errorf("timeout error should mention address: %v", err)
	}
}

func TestQueryAndSendRespectContextCancellation(t *testing.T) {
	serverPort := startCustomFakeOSC(t, func(*goosc.Message, func(*goosc.Message)) {})
	port := freeUDPPort(t)

	c, err := NewClient("127.0.0.1", serverPort, port, 5*time.Second)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	defer func() { _ = c.Close() }()

	canceled, cancel := context.WithCancel(context.Background())
	cancel()

	if err := c.Send(canceled, "/live/song/start_playing"); !errors.Is(err, context.Canceled) {
		t.Errorf("Send(canceled) = %v, want context.Canceled", err)
	}
	if _, err := c.Query(canceled, "/live/test"); !errors.Is(err, context.Canceled) {
		t.Errorf("Query(canceled) = %v, want context.Canceled", err)
	}

	ctx, cancelInFlight := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer cancelInFlight()
	_, err = QueryWithTimeout(ctx, c, 5*time.Second, "/live/test")
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("in-flight canceled Query = %v, want context.DeadlineExceeded", err)
	}
	if c.hasPending() {
		t.Error("pending waiter was not cleaned up after context cancellation")
	}
}

func TestStaleReplyAfterTimeoutIsNotMisrouted(t *testing.T) {
	var mu sync.Mutex
	var releaseFirst func()
	firstArrived := make(chan struct{})

	serverPort := startCustomFakeOSC(t, func(msg *goosc.Message, send func(*goosc.Message)) {
		if msg.Address != "/live/track/get/volume" || len(msg.Arguments) < 1 {
			return
		}
		track, _ := AsInt(msg.Arguments[0])
		if track == 0 {
			// Delay track 0's reply until query #2 (for track 1) is in flight.
			mu.Lock()
			releaseFirst = func() {
				r := goosc.NewMessage(msg.Address)
				r.Append(int32(0), float32(0.11))
				send(r)
			}
			mu.Unlock()
			close(firstArrived)
			return
		}
		if track == 1 {
			// First send the late/stale reply for track 0, then the real reply for track 1.
			mu.Lock()
			fn := releaseFirst
			mu.Unlock()
			if fn != nil {
				fn()
			}
			time.Sleep(15 * time.Millisecond)
			r := goosc.NewMessage(msg.Address)
			r.Append(int32(1), float32(0.85))
			send(r)
		}
	})

	port := freeUDPPort(t)
	c, err := NewClient("127.0.0.1", serverPort, port, 50*time.Millisecond)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	defer func() { _ = c.Close() }()

	// Query #1 for track 0 times out before its reply is sent.
	_, err = QueryWithTimeout(context.Background(), c, 40*time.Millisecond, "/live/track/get/volume", int32(0))
	if !errors.Is(err, ErrQueryTimeout) {
		t.Fatalf("query #1 err = %v, want ErrQueryTimeout", err)
	}
	<-firstArrived

	// Query #2 for track 1 must ignore the stale [0, 0.11] reply and receive [1, 0.85].
	res, err := QueryWithTimeout(context.Background(), c, 500*time.Millisecond, "/live/track/get/volume", int32(1))
	if err != nil {
		t.Fatalf("query #2 err = %v", err)
	}
	if len(res) != 2 {
		t.Fatalf("query #2 res = %v, want 2 elements", res)
	}
	gotTrack, _ := AsInt(res[0])
	gotVol, _ := AsFloat64(res[1])
	if gotTrack != 1 || gotVol < 0.8 {
		t.Errorf("query #2 got stale reply: track=%d vol=%v, want track=1 vol=0.85", gotTrack, gotVol)
	}
}

func TestErrorReplyWithoutEchoedIndicesStillMatches(t *testing.T) {
	serverPort := startCustomFakeOSC(t, func(msg *goosc.Message, send func(*goosc.Message)) {
		reply := goosc.NewMessage(msg.Address)
		reply.Append("invalid_track_index")
		send(reply)
	})
	port := freeUDPPort(t)
	c, err := NewClient("127.0.0.1", serverPort, port, 500*time.Millisecond)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	defer func() { _ = c.Close() }()

	res, err := c.Query(context.Background(), "/live/track/get/volume_db", int32(99))
	if err != nil {
		t.Fatalf("Query error = %v", err)
	}
	if len(res) != 1 || res[0] != "invalid_track_index" {
		t.Errorf("res = %v, want [invalid_track_index]", res)
	}
}

func TestIdleClientReleasesReplyPort(t *testing.T) {
	serverPort := startFakeAbletonOSC(t)
	port := freeUDPPort(t)

	c, err := NewClient("127.0.0.1", serverPort, port, 500*time.Millisecond)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	defer func() { _ = c.Close() }()
	c.idleAfter = 40 * time.Millisecond

	if _, err := c.Query(context.Background(), "/live/test"); err != nil {
		t.Fatalf("Query: %v", err)
	}
	if canBind(port) {
		t.Fatal("reply port was not held right after a query")
	}

	// A session that went quiet must not keep other sessions locked out.
	waitUntilBindable(t, port, time.Second)
}

func TestHeldClientKeepsReplyPortWhileQuiet(t *testing.T) {
	serverPort := startFakeAbletonOSC(t)
	port := freeUDPPort(t)

	c, err := NewClient("127.0.0.1", serverPort, port, 500*time.Millisecond)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	defer func() { _ = c.Close() }()
	c.idleAfter = 40 * time.Millisecond

	release := c.Hold()
	if _, err := c.Query(context.Background(), "/live/test"); err != nil {
		t.Fatalf("Query: %v", err)
	}

	// A tool waiting out a few bars sends nothing for a while. Losing the port
	// here could leave Live recording with no way to send the stop.
	time.Sleep(200 * time.Millisecond)
	if canBind(port) {
		t.Fatal("reply port was released while a tool call was still running")
	}

	release()
	waitUntilBindable(t, port, time.Second)
}

func TestDispatchBundle(t *testing.T) {
	c, err := NewClient("127.0.0.1", 11000, 11001, 100*time.Millisecond)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	ch := make(chan []any, 1)
	timer := time.NewTimer(time.Second)
	defer timer.Stop()
	c.mu.Lock()
	c.pending["/live/test"] = []waitItem{{ch: ch, timer: timer}}
	c.mu.Unlock()

	nested := goosc.NewBundle(time.Now())
	m := goosc.NewMessage("/live/test")
	m.Append("ok")
	if err := nested.Append(m); err != nil {
		t.Fatalf("nested.Append: %v", err)
	}
	outer := goosc.NewBundle(time.Now())
	if err := outer.Append(nested); err != nil {
		t.Fatalf("outer.Append: %v", err)
	}

	c.dispatchPacket(outer)
	select {
	case got := <-ch:
		if len(got) != 1 || got[0] != "ok" {
			t.Errorf("got = %v, want [ok]", got)
		}
	default:
		t.Fatal("bundle message was not delivered")
	}
}
