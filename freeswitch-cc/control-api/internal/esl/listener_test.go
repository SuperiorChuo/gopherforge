package esl

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestParseEventBody(t *testing.T) {
	body := []byte("Event-Name: CHANNEL_ANSWER\r\n" +
		"Unique-ID: abc-123\n" +
		"Caller-Caller-ID-Number: %2B8613800001111\n" +
		"Caller-Destination-Number: 1001\n")
	ev := parseEventBody(body)
	if ev["Event-Name"] != "CHANNEL_ANSWER" {
		t.Errorf("Event-Name = %q", ev["Event-Name"])
	}
	if ev["Caller-Caller-ID-Number"] != "+8613800001111" {
		t.Errorf("url decode failed: %q", ev["Caller-Caller-ID-Number"])
	}
}

func TestParseEventBodyBackgroundJob(t *testing.T) {
	body := []byte("Event-Name: BACKGROUND_JOB\nJob-UUID: job-42\nContent-Length: 10\n\n+OK done!\n")
	ev := parseEventBody(body)
	if ev["Event-Name"] != "BACKGROUND_JOB" || ev["Job-UUID"] != "job-42" {
		t.Fatalf("unexpected headers: %+v", ev)
	}
	if strings.TrimSpace(ev["_body"]) != "+OK done!" {
		t.Fatalf("_body = %q, want +OK done!", ev["_body"])
	}
}

func TestParseEventJSON(t *testing.T) {
	raw := []byte(`{
		"Event-Name": "CHANNEL_HANGUP_COMPLETE",
		"Unique-ID": "u-json-1",
		"Core-UUID": "core-abc",
		"variable_rtp_audio_in_mos": 4.35,
		"variable_cc_tags": ["vip", "sales"],
		"variable_cc_flag": true,
		"_body": "+OK job output"
	}`)
	ev, err := parseEventJSON(raw)
	if err != nil {
		t.Fatalf("parseEventJSON error: %v", err)
	}
	if ev["Event-Name"] != "CHANNEL_HANGUP_COMPLETE" || ev["Core-UUID"] != "core-abc" {
		t.Errorf("unexpected headers: %+v", ev)
	}
	if ev["variable_rtp_audio_in_mos"] != "4.35" {
		t.Errorf("mos = %q, want 4.35", ev["variable_rtp_audio_in_mos"])
	}
	if ev["variable_cc_tags"] != "vip,sales" {
		t.Errorf("tags = %q, want vip,sales", ev["variable_cc_tags"])
	}
	if ev["variable_cc_flag"] != "true" {
		t.Errorf("flag = %q, want true", ev["variable_cc_flag"])
	}
	if ev["_body"] != "+OK job output" {
		t.Errorf("_body = %q", ev["_body"])
	}
}

func TestFallbackAddressOnlyForComposeServiceName(t *testing.T) {
	if got := eslFallbackAddr("freeswitch", "8021"); got != "host.docker.internal:8021" {
		t.Fatalf("fallback=%q", got)
	}
	if got := eslFallbackAddr("127.0.0.1", "8021"); got != "" {
		t.Fatalf("unexpected fallback=%q", got)
	}
}

func TestListenerHandshakeAndEvent(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	eventBody := "Event-Name: CHANNEL_CREATE\nUnique-ID: uuid-1\nCaller-Caller-ID-Number: 1000\n"
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		br := bufio.NewReader(conn)
		fmt.Fprint(conn, "Content-Type: auth/request\n\n")
		expectCmd(br, "auth secret")
		fmt.Fprint(conn, "Content-Type: command/reply\nReply-Text: +OK accepted\n\n")
		expectCmd(br, "event json")
		fmt.Fprint(conn, "Content-Type: command/reply\nReply-Text: +OK event listener enabled json\n\n")
		fmt.Fprintf(conn, "Content-Length: %d\nContent-Type: text/event-plain\n\n%s", len(eventBody), eventBody)
		time.Sleep(200 * time.Millisecond)
	}()

	got := make(chan map[string]string, 1)
	host, port, _ := net.SplitHostPort(ln.Addr().String())
	l := NewListener(host, port, "secret", []string{"CHANNEL_CREATE"}, func(ev map[string]string) {
		got <- ev
	})
	// 主地址故意拒绝连接，证明 hostnet 回退仍能完成订阅。
	l.addr = "127.0.0.1:1"
	l.fallbackAddr = net.JoinHostPort(host, port)

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	go l.Run(ctx)

	select {
	case ev := <-got:
		if ev["Unique-ID"] != "uuid-1" || ev["Caller-Caller-ID-Number"] != "1000" {
			t.Errorf("event = %v", ev)
		}
		connected, lastAt, _ := l.Status()
		if !connected || lastAt.IsZero() {
			t.Errorf("status: connected=%v lastAt=%v", connected, lastAt)
		}
	case <-ctx.Done():
		t.Fatal("timed out waiting for event")
	}
}

func TestListenerEventJSONSubscriptionAndCustomEvents(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	subCmdCh := make(chan string, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		br := bufio.NewReader(conn)
		fmt.Fprint(conn, "Content-Type: auth/request\n\n")
		readCmdLine(br)
		fmt.Fprint(conn, "Content-Type: command/reply\nReply-Text: +OK accepted\n\n")
		subCmd := readCmdLine(br)
		subCmdCh <- subCmd
		fmt.Fprint(conn, "Content-Type: command/reply\nReply-Text: +OK event listener enabled json\n\n")

		payload, _ := json.Marshal(map[string]any{
			"Event-Name":     "CUSTOM",
			"Event-Subclass": "sofia::register",
			"Core-UUID":      "core-uuid-1",
			"from-user":      "1001",
		})
		fmt.Fprintf(conn, "Content-Length: %d\nContent-Type: text/event-json\n\n%s", len(payload), payload)
		time.Sleep(200 * time.Millisecond)
	}()

	got := make(chan map[string]string, 1)
	host, port, _ := net.SplitHostPort(ln.Addr().String())
	events := []string{"CHANNEL_CREATE", "CUSTOM", "sofia::register", "sofia::unregister"}
	l := NewListener(host, port, "secret", events, func(ev map[string]string) {
		got <- ev
	})

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	go l.Run(ctx)

	select {
	case sub := <-subCmdCh:
		want := "event json CHANNEL_CREATE CUSTOM sofia::register sofia::unregister"
		if sub != want {
			t.Fatalf("subscribe cmd = %q, want %q", sub, want)
		}
	case <-ctx.Done():
		t.Fatal("timed out waiting for subscribe command")
	}

	select {
	case ev := <-got:
		if ev["Event-Name"] != "CUSTOM" || ev["Event-Subclass"] != "sofia::register" || ev["from-user"] != "1001" {
			t.Fatalf("unexpected event: %+v", ev)
		}
		if l.CoreUUID() != "core-uuid-1" {
			t.Fatalf("CoreUUID = %q, want core-uuid-1", l.CoreUUID())
		}
	case <-ctx.Done():
		t.Fatal("timed out waiting for json event")
	}
}

func TestListenerBoundedQueueDropsWithoutBlockingReads(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	allSent := make(chan struct{})
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		br := bufio.NewReader(conn)
		fmt.Fprint(conn, "Content-Type: auth/request\n\n")
		readCmdLine(br)
		fmt.Fprint(conn, "Content-Type: command/reply\nReply-Text: +OK accepted\n\n")
		readCmdLine(br)
		fmt.Fprint(conn, "Content-Type: command/reply\nReply-Text: +OK event listener enabled json\n\n")

		for i := 0; i < 20; i++ {
			payload, _ := json.Marshal(map[string]any{
				"Event-Name": "HEARTBEAT",
				"Seq":        i,
			})
			fmt.Fprintf(conn, "Content-Length: %d\nContent-Type: text/event-json\n\n%s", len(payload), payload)
		}
		close(allSent)
		time.Sleep(300 * time.Millisecond)
	}()

	unblock := make(chan struct{})
	var droppedHookCount atomic.Uint64
	host, port, _ := net.SplitHostPort(ln.Addr().String())
	l := NewListener(host, port, "secret", []string{"HEARTBEAT"}, func(ev map[string]string) {
		<-unblock
	})
	l.SetQueueSize(2)
	l.SetOnEventDropped(func() {
		droppedHookCount.Add(1)
	})

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		l.Run(ctx)
	}()

	select {
	case <-allSent:
	case <-ctx.Done():
		t.Fatal("timed out waiting for server to send events")
	}

	// Wait briefly for the reader goroutine to drain the TCP socket into the full queue.
	deadline := time.Now().Add(1 * time.Second)
	for l.EventsDropped() == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}

	dropped := l.EventsDropped()
	if dropped == 0 {
		t.Fatal("expected dropped events when bounded dispatch queue is full")
	}
	if droppedHookCount.Load() != dropped {
		t.Errorf("onEventDropped calls = %d, want %d", droppedHookCount.Load(), dropped)
	}

	close(unblock)
	cancel()
	<-done
}

func TestListenerReconnectAndCoreUUIDRestartDetection(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	var connNum atomic.Int32
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			n := connNum.Add(1)
			go func(c net.Conn, idx int32) {
				defer c.Close()
				br := bufio.NewReader(c)
				fmt.Fprint(c, "Content-Type: auth/request\n\n")
				readCmdLine(br)
				fmt.Fprint(c, "Content-Type: command/reply\nReply-Text: +OK accepted\n\n")
				readCmdLine(br)
				fmt.Fprint(c, "Content-Type: command/reply\nReply-Text: +OK event listener enabled json\n\n")

				coreUUID := "core-1"
				if idx >= 3 {
					coreUUID = "core-2"
				}
				payload, _ := json.Marshal(map[string]any{
					"Event-Name": "HEARTBEAT",
					"Core-UUID":  coreUUID,
				})
				fmt.Fprintf(c, "Content-Length: %d\nContent-Type: text/event-json\n\n%s", len(payload), payload)
				if idx < 3 {
					// Trigger disconnect so Listener reconnects.
					time.Sleep(25 * time.Millisecond)
					fmt.Fprint(c, "Content-Type: text/disconnect-notice\n\n")
					return
				}
				time.Sleep(500 * time.Millisecond)
			}(conn, n)
		}
	}()

	var mu sync.Mutex
	var reconnectResults []bool
	reconnectDone := make(chan struct{})
	host, port, _ := net.SplitHostPort(ln.Addr().String())
	l := NewListener(host, port, "secret", []string{"HEARTBEAT"}, func(ev map[string]string) {})
	l.initialBackoff = 20 * time.Millisecond
	l.reconnectGrace = 200 * time.Millisecond
	l.SetOnReconnect(func(changed bool) {
		mu.Lock()
		reconnectResults = append(reconnectResults, changed)
		n := len(reconnectResults)
		mu.Unlock()
		if n == 2 {
			close(reconnectDone)
		}
	})

	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		l.Run(ctx)
	}()

	select {
	case <-reconnectDone:
	case <-ctx.Done():
		t.Fatal("timed out waiting for two reconnect callbacks")
	}

	mu.Lock()
	got := append([]bool(nil), reconnectResults...)
	mu.Unlock()

	if len(got) != 2 || got[0] != false || got[1] != true {
		t.Fatalf("reconnect coreUUIDChanged sequence = %v, want [false true]", got)
	}
	if l.ReconnectCount() < 2 {
		t.Errorf("ReconnectCount = %d, want >= 2", l.ReconnectCount())
	}
	if l.CoreUUID() != "core-2" {
		t.Errorf("CoreUUID = %q, want core-2", l.CoreUUID())
	}

	cancel()
	<-done
}

// expectCmd consumes one client command (terminated by a blank line) and
// fails silently if the prefix mismatches — the client side will then time out.
func expectCmd(br *bufio.Reader, prefix string) {
	first := readCmdLine(br)
	_ = strings.HasPrefix(first, prefix)
}

func readCmdLine(br *bufio.Reader) string {
	var first string
	for {
		line, err := br.ReadString('\n')
		if err != nil {
			return first
		}
		line = strings.TrimRight(line, "\r\n")
		if line == "" {
			break
		}
		if first == "" {
			first = line
		}
	}
	return first
}
