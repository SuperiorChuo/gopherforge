package esl

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"strings"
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
}

func New(host, port, password string) *Client {
	return &Client{
		addr:         net.JoinHostPort(host, port),
		fallbackAddr: eslFallbackAddr(host, port),
		password:     password,
		pool:         make(chan *eslConn, eslPoolSize),
	}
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
	resp, err := c.exec("bgapi", cmd)
	if err != nil {
		return "", err
	}
	for _, line := range strings.Split(resp, "\n") {
		if v, ok := strings.CutPrefix(strings.TrimRight(line, "\r"), "Reply-Text: "); ok {
			return v, nil
		}
	}
	return strings.TrimSpace(resp), nil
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
