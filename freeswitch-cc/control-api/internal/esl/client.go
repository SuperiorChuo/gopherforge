package esl

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"time"
)

const eslPoolSize = 4

type eslConn struct {
	conn net.Conn
	r    *bufio.Reader
}

// Client is a pooled FreeSWITCH Event Socket outbound client (FS-M1).
type Client struct {
	addr         string
	fallbackAddr string
	password     string
	pool         chan *eslConn

	listenerMu sync.RWMutex
	listener   *Listener
}

func New(host, port, password string) *Client {
	return &Client{
		addr:         net.JoinHostPort(host, port),
		fallbackAddr: eslFallbackAddr(host, port),
		password:     password,
		pool:         make(chan *eslConn, eslPoolSize),
	}
}

// AttachListener connects a running ESL Listener to this Client so BgAPI can
// await matching BACKGROUND_JOB events via the Listener's Job-UUID map without
// holding a pooled socket open.
func (c *Client) AttachListener(l *Listener) {
	c.listenerMu.Lock()
	c.listener = l
	c.listenerMu.Unlock()
}

func (c *Client) attachedListener() *Listener {
	c.listenerMu.RLock()
	l := c.listener
	c.listenerMu.RUnlock()
	return l
}

func (c *Client) API(cmd string) (string, error) {
	resp, err := c.exec("api", cmd)
	if err != nil {
		return "", err
	}
	return trimBody(resp), nil
}

// Bgapi fires a non-blocking API command (originate 等待接听可达 30s，不能
// 占着同步连接) and returns the Reply-Text (含 Job-UUID).
func (c *Client) Bgapi(cmd string) (string, error) {
	replyText, _, err := c.BgapiWithJob(cmd)
	return replyText, err
}

// BgapiWithJob fires a non-blocking bgapi command and returns both the
// Reply-Text and the extracted Job-UUID without waiting for BACKGROUND_JOB.
func (c *Client) BgapiWithJob(cmd string) (string, string, error) {
	resp, err := c.exec("bgapi", cmd)
	if err != nil {
		return "", "", err
	}
	replyText, jobUUID := parseBgapiReply(resp)
	if replyText == "" {
		replyText = strings.TrimSpace(resp)
	}
	return replyText, jobUUID, nil
}

// BgAPI executes a non-blocking FreeSWITCH bgapi command and waits for the
// corresponding BACKGROUND_JOB result until ctx is cancelled. When a Listener
// is attached via AttachListener, it uses the pooled client to dispatch the job
// and awaits the Job-UUID on the shared Listener; otherwise it runs on a
// dedicated short-lived ESL connection subscribed to BACKGROUND_JOB.
func (c *Client) BgAPI(ctx context.Context, cmd string) (string, error) {
	if containsControlChars(cmd) {
		return "", fmt.Errorf("esl command contains invalid control characters")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if l := c.attachedListener(); l != nil {
		resp, err := c.exec("bgapi", cmd)
		if err != nil {
			return "", err
		}
		replyText, jobUUID := parseBgapiReply(resp)
		if strings.HasPrefix(replyText, "-ERR") {
			return "", fmt.Errorf("esl bgapi failed: %s", replyText)
		}
		if jobUUID == "" {
			return replyText, nil
		}
		return l.WaitJob(ctx, jobUUID)
	}
	return c.bgAPIStandalone(ctx, cmd)
}

func (c *Client) bgAPIStandalone(ctx context.Context, cmd string) (string, error) {
	if containsControlChars(c.password) {
		return "", fmt.Errorf("esl auth: invalid control characters in password")
	}
	d := net.Dialer{Timeout: 3 * time.Second}
	conn, err := d.DialContext(ctx, "tcp", c.addr)
	if err != nil && c.fallbackAddr != "" {
		conn, err = d.DialContext(ctx, "tcp", c.fallbackAddr)
	}
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", fmt.Errorf("esl dial: %w", err)
	}
	defer conn.Close()

	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
			_ = conn.Close()
		case <-done:
		}
	}()

	r := bufio.NewReader(conn)
	if _, _, err := readMessage(r); err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", fmt.Errorf("esl greeting: %w", err)
	}
	if _, err := fmt.Fprintf(conn, "auth %s\n\n", c.password); err != nil {
		return "", err
	}
	authHdr, _, err := readMessage(r)
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", fmt.Errorf("esl auth reply: %w", err)
	}
	if !strings.HasPrefix(authHdr["Reply-Text"], "+OK") {
		return "", fmt.Errorf("esl auth failed: %s", authHdr["Reply-Text"])
	}
	if _, err := fmt.Fprintf(conn, "event json BACKGROUND_JOB\n\n"); err != nil {
		return "", err
	}
	subHdr, _, err := readMessage(r)
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", fmt.Errorf("esl subscribe reply: %w", err)
	}
	if !strings.HasPrefix(subHdr["Reply-Text"], "+OK") {
		return "", fmt.Errorf("esl subscribe failed: %s", subHdr["Reply-Text"])
	}
	if _, err := fmt.Fprintf(conn, "bgapi %s\n\n", cmd); err != nil {
		return "", err
	}

	var jobUUID string
	seen := make(map[string]string)
	for {
		hdr, body, err := readMessage(r)
		if err != nil {
			if ctx.Err() != nil {
				return "", ctx.Err()
			}
			return "", fmt.Errorf("esl bgapi read: %w", err)
		}
		switch hdr["Content-Type"] {
		case "command/reply":
			rt := hdr["Reply-Text"]
			if strings.HasPrefix(rt, "-ERR") {
				return "", fmt.Errorf("esl bgapi failed: %s", rt)
			}
			jobUUID = hdr["Job-UUID"]
			if jobUUID == "" {
				jobUUID = extractJobUUIDFromReply(rt)
			}
			if jobUUID == "" {
				return rt, nil
			}
			if res, ok := seen[jobUUID]; ok {
				return res, nil
			}
		case "text/event-json":
			ev, perr := parseEventJSON(body)
			if perr != nil || ev["Event-Name"] != "BACKGROUND_JOB" {
				continue
			}
			id := ev["Job-UUID"]
			res := strings.TrimSpace(ev["_body"])
			if jobUUID != "" && id == jobUUID {
				return res, nil
			}
			if id != "" {
				seen[id] = res
			}
		case "text/event-plain":
			ev := parseEventBody(body)
			if ev["Event-Name"] != "BACKGROUND_JOB" {
				continue
			}
			id := ev["Job-UUID"]
			res := strings.TrimSpace(ev["_body"])
			if jobUUID != "" && id == jobUUID {
				return res, nil
			}
			if id != "" {
				seen[id] = res
			}
		case "text/disconnect-notice":
			return "", fmt.Errorf("esl disconnect notice")
		}
	}
}

func parseBgapiReply(resp string) (replyText, jobUUID string) {
	for _, line := range strings.Split(resp, "\n") {
		trimmed := strings.TrimRight(line, "\r")
		if v, ok := strings.CutPrefix(trimmed, "Reply-Text: "); ok {
			replyText = strings.TrimSpace(v)
		} else if v, ok := strings.CutPrefix(trimmed, "Job-UUID: "); ok {
			jobUUID = strings.TrimSpace(v)
		}
	}
	if jobUUID == "" && replyText != "" {
		jobUUID = extractJobUUIDFromReply(replyText)
	}
	return replyText, jobUUID
}

func extractJobUUIDFromReply(replyText string) string {
	idx := strings.Index(replyText, "Job-UUID:")
	if idx < 0 {
		return ""
	}
	rest := strings.TrimSpace(replyText[idx+len("Job-UUID:"):])
	if fields := strings.Fields(rest); len(fields) > 0 {
		return fields[0]
	}
	return ""
}

func (c *Client) dialAuth() (*eslConn, error) {
	if containsControlChars(c.password) {
		return nil, fmt.Errorf("esl auth: invalid control characters in password")
	}
	conn, err := net.DialTimeout("tcp", c.addr, 3*time.Second)
	if err != nil && c.fallbackAddr != "" {
		conn, err = net.DialTimeout("tcp", c.fallbackAddr, 3*time.Second)
	}
	if err != nil {
		return nil, fmt.Errorf("esl dial: %w", err)
	}
	_ = conn.SetDeadline(time.Now().Add(8 * time.Second))
	r := bufio.NewReader(conn)
	if _, err := readESLMessage(r); err != nil {
		_ = conn.Close()
		return nil, err
	}
	if _, err := fmt.Fprintf(conn, "auth %s\n\n", c.password); err != nil {
		_ = conn.Close()
		return nil, err
	}
	authMsg, err := readESLMessage(r)
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	if !strings.Contains(authMsg, "Reply-Text: +OK") {
		_ = conn.Close()
		return nil, fmt.Errorf("esl auth failed: %s", trimBody(authMsg))
	}
	return &eslConn{conn: conn, r: r}, nil
}

func (c *Client) getConn() (*eslConn, bool, error) {
	select {
	case ec := <-c.pool:
		return ec, true, nil
	default:
		ec, err := c.dialAuth()
		return ec, false, err
	}
}

func (c *Client) putConn(ec *eslConn) {
	if ec == nil {
		return
	}
	_ = ec.conn.SetDeadline(time.Time{})
	select {
	case c.pool <- ec:
	default:
		_ = ec.conn.Close()
	}
}

func (c *Client) exec(verb, cmd string) (string, error) {
	if containsControlChars(verb) || containsControlChars(cmd) {
		return "", fmt.Errorf("esl command contains invalid control characters")
	}
	ec, reused, err := c.getConn()
	if err != nil {
		return "", err
	}
	resp, err := c.execOn(ec, verb, cmd)
	if err != nil && reused {
		// Stale pooled socket: close and retry once on a fresh authenticated connection.
		_ = ec.conn.Close()
		ec, err = c.dialAuth()
		if err != nil {
			return "", err
		}
		resp, err = c.execOn(ec, verb, cmd)
	}
	if err != nil {
		_ = ec.conn.Close()
		return "", err
	}
	c.putConn(ec)
	return resp, nil
}

func (c *Client) execOn(ec *eslConn, verb, cmd string) (string, error) {
	_ = ec.conn.SetDeadline(time.Now().Add(8 * time.Second))
	if _, err := fmt.Fprintf(ec.conn, "%s %s\n\n", verb, cmd); err != nil {
		return "", err
	}
	return readESLMessage(ec.r)
}

func (c *Client) Ping() error {
	_, err := c.API("status")
	return err
}

func readESLMessage(r *bufio.Reader) (string, error) {
	var b strings.Builder
	contentLen := 0
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return b.String(), err
		}
		b.WriteString(line)
		lower := strings.ToLower(line)
		if strings.HasPrefix(lower, "content-length:") {
			fmt.Sscanf(strings.TrimSpace(line[len("Content-Length:"):]), "%d", &contentLen)
		}
		if line == "\n" || line == "\r\n" {
			break
		}
	}
	if contentLen > 0 {
		buf := make([]byte, contentLen)
		if _, err := io.ReadFull(r, buf); err != nil {
			return b.String(), err
		}
		b.Write(buf)
	}
	return b.String(), nil
}

func eslFallbackAddr(host, port string) string {
	if host == "freeswitch" {
		return net.JoinHostPort("host.docker.internal", port)
	}
	return ""
}

func containsControlChars(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] == 0x7f {
			return true
		}
	}
	return false
}

func trimBody(msg string) string {
	idx := strings.Index(msg, "\n\n")
	if idx < 0 {
		idx = strings.Index(msg, "\r\n\r\n")
		if idx < 0 {
			return strings.TrimSpace(msg)
		}
		return strings.TrimSpace(msg[idx+4:])
	}
	return strings.TrimSpace(msg[idx+2:])
}
