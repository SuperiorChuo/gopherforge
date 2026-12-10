package channel

import (
	"context"
	"crypto/tls"
	"encoding/base64"
	"fmt"
	"html"
	"net"
	"net/smtp"
	"strings"
	"time"
)

// SMTPConfig for outbound mail. Empty Host disables the sender.
type SMTPConfig struct {
	Host     string
	Port     string
	User     string
	Password string
	From     string // "Name <addr@x.com>" or bare address
	UseTLS   bool   // implicit TLS (default on port 465)
	StartTLS bool   // explicit STARTTLS upgrade
}

// SMTPEmail is an SMTP adapter supporting plain, STARTTLS (587), implicit TLS (465),
// and multipart/alternative (plain + HTML) emails.
type SMTPEmail struct {
	cfg SMTPConfig
}

func NewSMTPEmail(cfg SMTPConfig) *SMTPEmail {
	return &SMTPEmail{cfg: cfg}
}

// NewDynamicSMTPEmail resolves SMTP config on every check/send (DB hot-reload).
func NewDynamicSMTPEmail(resolve func(context.Context) SMTPConfig) EmailSender {
	return &dynamicSMTPEmail{resolve: resolve}
}

type dynamicSMTPEmail struct {
	resolve func(context.Context) SMTPConfig
}

func (d *dynamicSMTPEmail) Name() string { return "smtp" }

func (d *dynamicSMTPEmail) Enabled() bool {
	return NewSMTPEmail(d.resolve(context.Background())).Enabled()
}

func (d *dynamicSMTPEmail) Send(ctx context.Context, to string, p Payload) error {
	return NewSMTPEmail(d.resolve(ctx)).Send(ctx, to, p)
}

func (s *SMTPEmail) Name() string { return "smtp" }

func (s *SMTPEmail) Enabled() bool {
	return s != nil && strings.TrimSpace(s.cfg.Host) != "" && strings.TrimSpace(s.cfg.From) != ""
}

func (s *SMTPEmail) Send(ctx context.Context, to string, p Payload) error {
	if !s.Enabled() {
		return fmt.Errorf("smtp disabled")
	}
	to = strings.TrimSpace(to)
	if to == "" || !strings.Contains(to, "@") {
		return fmt.Errorf("invalid email")
	}
	from := strings.TrimSpace(s.cfg.From)
	fromAddr := from
	if i := strings.LastIndex(from, "<"); i >= 0 {
		if j := strings.LastIndex(from, ">"); j > i {
			fromAddr = strings.TrimSpace(from[i+1 : j])
		}
	}
	port := strings.TrimSpace(s.cfg.Port)
	if port == "" {
		port = "587"
	}
	addr := net.JoinHostPort(strings.TrimSpace(s.cfg.Host), port)

	plainBody := p.Content
	if p.Link != "" {
		plainBody = plainBody + "\n\n链接: " + p.Link
	}
	msg := buildMultipartMIME(from, to, p.Title, plainBody, buildHTMLBody(p.Title, p.Content, p.Link))

	var auth smtp.Auth
	if s.cfg.User != "" {
		auth = smtp.PlainAuth("", s.cfg.User, s.cfg.Password, strings.TrimSpace(s.cfg.Host))
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	useImplicitTLS := s.cfg.UseTLS || port == "465"
	sendCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	return sendSMTP(sendCtx, addr, strings.TrimSpace(s.cfg.Host), useImplicitTLS, s.cfg.StartTLS, auth, fromAddr, to, msg)
}

func sendSMTP(ctx context.Context, addr, host string, implicitTLS, requireStartTLS bool, auth smtp.Auth, fromAddr, to string, msg []byte) error {
	dialer := &net.Dialer{Timeout: 15 * time.Second}
	tlsCfg := &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}

	var (
		conn net.Conn
		err  error
	)
	if implicitTLS {
		tlsDialer := tls.Dialer{NetDialer: dialer, Config: tlsCfg}
		conn, err = tlsDialer.DialContext(ctx, "tcp", addr)
	} else {
		conn, err = dialer.DialContext(ctx, "tcp", addr)
	}
	if err != nil {
		return err
	}
	defer conn.Close()

	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}

	client, err := smtp.NewClient(conn, host)
	if err != nil {
		return err
	}
	defer client.Close()

	if !implicitTLS {
		if ok, _ := client.Extension("STARTTLS"); ok {
			if err := client.StartTLS(tlsCfg); err != nil {
				return err
			}
		} else if requireStartTLS {
			return fmt.Errorf("smtp server does not support STARTTLS")
		}
	}

	if auth != nil {
		if ok, _ := client.Extension("AUTH"); !ok {
			return fmt.Errorf("smtp server does not support AUTH")
		}
		if err := client.Auth(auth); err != nil {
			return err
		}
	}
	if err := client.Mail(fromAddr); err != nil {
		return err
	}
	if err := client.Rcpt(to); err != nil {
		return err
	}
	w, err := client.Data()
	if err != nil {
		return err
	}
	if _, err := w.Write(msg); err != nil {
		_ = w.Close()
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	return client.Quit()
}

func buildHTMLBody(title, content, link string) string {
	safeTitle := html.EscapeString(title)
	safeContent := strings.ReplaceAll(html.EscapeString(content), "\n", "<br/>")
	var linkBlock string
	if l := strings.TrimSpace(link); l != "" && (strings.HasPrefix(l, "http://") || strings.HasPrefix(l, "https://")) {
		safeLink := html.EscapeString(l)
		linkBlock = fmt.Sprintf(
			`<div style="margin-top:20px"><a href="%s" style="display:inline-block;padding:10px 18px;background:#2563eb;color:#ffffff;text-decoration:none;border-radius:6px;font-weight:600;font-size:14px">查看详情</a></div>`,
			safeLink,
		)
	} else if l != "" {
		linkBlock = fmt.Sprintf(`<p style="margin-top:16px;color:#64748b;font-size:13px">路径: <code>%s</code></p>`, html.EscapeString(l))
	}
	return fmt.Sprintf(
		`<!doctype html><html><body style="margin:0;padding:24px;background:#f8fafc;font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,sans-serif;color:#0f172a"><div style="max-width:600px;margin:0 auto;background:#ffffff;border:1px solid #e2e8f0;border-radius:10px;padding:24px"><h2 style="margin:0 0 12px;font-size:18px;color:#0f172a">%s</h2><div style="font-size:14px;line-height:1.7;color:#334155">%s</div>%s<hr style="margin:24px 0 12px;border:none;border-top:1px solid #e2e8f0"/><div style="font-size:12px;color:#94a3b8">GopherForge Notification Center</div></div></body></html>`,
		safeTitle, safeContent, linkBlock,
	)
}

func buildMultipartMIME(from, to, subject, plainBody, htmlBody string) []byte {
	const boundary = "gf-notify-alt-boundary-9d4e2a"
	var b strings.Builder
	b.WriteString("From: " + sanitizeHeaderVal(from) + "\r\n")
	b.WriteString("To: " + sanitizeHeaderVal(to) + "\r\n")
	b.WriteString("Subject: " + encodeSubject(subject) + "\r\n")
	b.WriteString("MIME-Version: 1.0\r\n")
	b.WriteString("Content-Type: multipart/alternative; boundary=\"" + boundary + "\"\r\n")
	b.WriteString("\r\n")
	b.WriteString("--" + boundary + "\r\n")
	b.WriteString("Content-Type: text/plain; charset=UTF-8\r\n")
	b.WriteString("Content-Transfer-Encoding: 8bit\r\n\r\n")
	b.WriteString(plainBody + "\r\n\r\n")
	b.WriteString("--" + boundary + "\r\n")
	b.WriteString("Content-Type: text/html; charset=UTF-8\r\n")
	b.WriteString("Content-Transfer-Encoding: 8bit\r\n\r\n")
	b.WriteString(htmlBody + "\r\n\r\n")
	b.WriteString("--" + boundary + "--\r\n")
	return []byte(b.String())
}

func sanitizeHeaderVal(s string) string {
	s = strings.ReplaceAll(s, "\r", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	return strings.TrimSpace(s)
}

// encodeSubject keeps ASCII subjects plain; non-ASCII use RFC 2047 UTF-8 B encoding.
func encodeSubject(s string) string {
	s = sanitizeHeaderVal(s)
	for _, r := range s {
		if r > 127 {
			return "=?UTF-8?B?" + base64.StdEncoding.EncodeToString([]byte(s)) + "?="
		}
	}
	return s
}
