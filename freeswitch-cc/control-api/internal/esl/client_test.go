package esl

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestClientRejectsControlChars(t *testing.T) {
	c := New("127.0.0.1", "8021", "secret")
	for _, cmd := range []string{
		"status\n\napi hupall",
		"status\r\n",
		"status\x00evil",
	} {
		if _, err := c.API(cmd); err == nil {
			t.Fatalf("API(%q) succeeded, want control-char rejection error", cmd)
		}
		if _, err := c.Bgapi(cmd); err == nil {
			t.Fatalf("Bgapi(%q) succeeded, want control-char rejection error", cmd)
		}
		if _, err := c.BgAPI(context.Background(), cmd); err == nil {
			t.Fatalf("BgAPI(%q) succeeded, want control-char rejection error", cmd)
		}
	}

	badPassClient := New("127.0.0.1", "8021", "pass\n\napi hupall")
	if _, err := badPassClient.API("status"); err == nil {
		t.Fatal("client with newline in password succeeded, want rejection")
	}
}

func TestClientBgAPIWithAttachedListener(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	var listenerMu sync.Mutex
	var listenerConn net.Conn
	listenerReady := make(chan struct{})

	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				br := bufio.NewReader(c)
				fmt.Fprint(c, "Content-Type: auth/request\n\n")
				readCmdLine(br) // auth
				fmt.Fprint(c, "Content-Type: command/reply\nReply-Text: +OK accepted\n\n")
				for {
					cmd := readCmdLine(br)
					if cmd == "" {
						return
					}
					if strings.HasPrefix(cmd, "event ") {
						fmt.Fprint(c, "Content-Type: command/reply\nReply-Text: +OK event listener enabled json\n\n")
						listenerMu.Lock()
						listenerConn = c
						listenerMu.Unlock()
						select {
						case <-listenerReady:
						default:
							close(listenerReady)
						}
						// Keep listener socket open until test finishes.
						_, _ = br.ReadByte()
						return
					}
					if strings.HasPrefix(cmd, "bgapi ") {
						jobID := "job-uuid-99"
						fmt.Fprintf(c, "Content-Type: command/reply\nReply-Text: +OK Job-UUID: %s\nJob-UUID: %s\n\n", jobID, jobID)
						go func() {
							time.Sleep(20 * time.Millisecond)
							listenerMu.Lock()
							lc := listenerConn
							listenerMu.Unlock()
							if lc == nil {
								return
							}
							payload, _ := json.Marshal(map[string]any{
								"Event-Name": "BACKGROUND_JOB",
								"Job-UUID":   jobID,
								"_body":      "+OK 550e8400-e29b-41d4-a716-446655440000\n",
							})
							fmt.Fprintf(lc, "Content-Length: %d\nContent-Type: text/event-json\n\n%s", len(payload), payload)
						}()
					}
				}
			}(conn)
		}
	}()

	host, port, _ := net.SplitHostPort(ln.Addr().String())
	listener := NewListener(host, port, "secret", []string{"BACKGROUND_JOB"}, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		listener.Run(ctx)
	}()

	select {
	case <-listenerReady:
	case <-ctx.Done():
		t.Fatal("timed out waiting for listener connection")
	}

	client := New(host, port, "secret")
	client.AttachListener(listener)

	out, err := client.BgAPI(ctx, "originate user/1000 &park")
	if err != nil {
		t.Fatalf("BgAPI error: %v", err)
	}
	if out != "+OK 550e8400-e29b-41d4-a716-446655440000" {
		t.Fatalf("BgAPI result = %q", out)
	}

	cancel()
	<-done
}

func TestClientBgAPIStandaloneAndTimeout(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				br := bufio.NewReader(c)
				fmt.Fprint(c, "Content-Type: auth/request\n\n")
				readCmdLine(br) // auth
				fmt.Fprint(c, "Content-Type: command/reply\nReply-Text: +OK accepted\n\n")
				readCmdLine(br) // event json BACKGROUND_JOB
				fmt.Fprint(c, "Content-Type: command/reply\nReply-Text: +OK event listener enabled json\n\n")
				cmd := readCmdLine(br)
				if strings.Contains(cmd, "slow_cmd") {
					fmt.Fprint(c, "Content-Type: command/reply\nReply-Text: +OK Job-UUID: slow-job\nJob-UUID: slow-job\n\n")
					time.Sleep(2 * time.Second)
					return
				}
				fmt.Fprint(c, "Content-Type: command/reply\nReply-Text: +OK Job-UUID: fast-job\nJob-UUID: fast-job\n\n")
				payload, _ := json.Marshal(map[string]any{
					"Event-Name": "BACKGROUND_JOB",
					"Job-UUID":   "fast-job",
					"_body":      "+OK standalone-result",
				})
				fmt.Fprintf(c, "Content-Length: %d\nContent-Type: text/event-json\n\n%s", len(payload), payload)
			}(conn)
		}
	}()

	host, port, _ := net.SplitHostPort(ln.Addr().String())
	client := New(host, port, "secret")

	res, err := client.BgAPI(context.Background(), "status")
	if err != nil {
		t.Fatalf("standalone BgAPI error: %v", err)
	}
	if res != "+OK standalone-result" {
		t.Fatalf("result = %q, want +OK standalone-result", res)
	}

	timeoutCtx, cancel := context.WithTimeout(context.Background(), 80*time.Millisecond)
	defer cancel()
	_, err = client.BgAPI(timeoutCtx, "slow_cmd")
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("timeout err = %v, want context.DeadlineExceeded", err)
	}
}

func TestClientBgapiWithJobExtractsJobUUID(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				br := bufio.NewReader(c)
				fmt.Fprint(c, "Content-Type: auth/request\n\n")
				readCmdLine(br) // auth
				fmt.Fprint(c, "Content-Type: command/reply\nReply-Text: +OK accepted\n\n")
				cmd := readCmdLine(br)
				if strings.Contains(cmd, "header-only") {
					fmt.Fprint(c, "Content-Type: command/reply\nReply-Text: +OK\nJob-UUID: hdr-job-2\n\n")
					return
				}
				fmt.Fprint(c, "Content-Type: command/reply\nReply-Text: +OK Job-UUID: inline-job-1\nJob-UUID: inline-job-1\n\n")
			}(conn)
		}
	}()

	host, port, _ := net.SplitHostPort(ln.Addr().String())
	client := New(host, port, "secret")

	reply, jobID, err := client.BgapiWithJob("originate user/1001 &park")
	if err != nil || reply != "+OK Job-UUID: inline-job-1" || jobID != "inline-job-1" {
		t.Fatalf("inline: reply=%q jobID=%q err=%v", reply, jobID, err)
	}
	reply2, jobID2, err := client.BgapiWithJob("header-only")
	if err != nil || reply2 != "+OK" || jobID2 != "hdr-job-2" {
		t.Fatalf("header-only: reply=%q jobID=%q err=%v", reply2, jobID2, err)
	}
	if _, _, err := client.BgapiWithJob("originate\n\napi hupall"); err == nil {
		t.Fatal("expected control-char rejection")
	}
}
