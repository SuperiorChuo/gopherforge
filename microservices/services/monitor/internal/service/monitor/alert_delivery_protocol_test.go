package monitor

import (
	"context"
	"io"
	"mime"
	"net"
	"net/mail"
	"net/textproto"
	"strings"
	"sync"
	"testing"
	"time"

	localmodel "github.com/go-admin-kit/services/monitor/internal/model"
	"github.com/go-admin-kit/services/monitor/internal/pkg/runtimeconfig"
)

type smtpEnvelope struct {
	from string
	to   string
	data []byte
}

// smtpLoopbackSink only accepts DATA on an ephemeral IPv4 loopback listener.
// It has no relay or forwarding code and never reads runtime business settings.
func smtpLoopbackSink(t *testing.T) (string, func() []smtpEnvelope) {
	t.Helper()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var received []smtpEnvelope
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			func() {
				defer conn.Close()
				_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
				protocol := textproto.NewConn(conn)
				if err := protocol.PrintfLine("220 loopback.invalid SMTP sink"); err != nil {
					return
				}
				var envelope smtpEnvelope
				for {
					line, err := protocol.ReadLine()
					if err != nil {
						return
					}
					switch {
					case strings.HasPrefix(line, "EHLO "), strings.HasPrefix(line, "HELO "):
						err = protocol.PrintfLine("250 loopback.invalid")
					case strings.HasPrefix(line, "MAIL FROM:"):
						envelope.from = strings.TrimPrefix(line, "MAIL FROM:")
						err = protocol.PrintfLine("250 accepted")
					case strings.HasPrefix(line, "RCPT TO:"):
						envelope.to = strings.TrimPrefix(line, "RCPT TO:")
						err = protocol.PrintfLine("250 accepted")
					case line == "DATA":
						if err = protocol.PrintfLine("354 end with dot"); err != nil {
							return
						}
						envelope.data, err = protocol.ReadDotBytes()
						if err != nil {
							return
						}
						mu.Lock()
						received = append(received, envelope)
						mu.Unlock()
						err = protocol.PrintfLine("250 stored locally")
					case line == "QUIT":
						_ = protocol.PrintfLine("221 goodbye")
						return
					default:
						err = protocol.PrintfLine("502 unsupported command")
					}
					if err != nil {
						return
					}
				}
			}()
		}
	}()
	t.Cleanup(func() {
		_ = listener.Close()
		<-done
	})
	return listener.Addr().String(), func() []smtpEnvelope {
		mu.Lock()
		defer mu.Unlock()
		return append([]smtpEnvelope(nil), received...)
	}
}

func TestAlertEmailDeliverySMTPProtocol(t *testing.T) {
	address, received := smtpLoopbackSink(t)
	// A nil sender selects the real shared mailer SMTP transport. This explicit
	// fake reader prevents fallback to business configuration or real contacts.
	email := NewAlertEmailNotifier(nil, alertEmailReaderStub{policy: runtimeconfig.EmailNotification{
		Enabled: true, SMTPHost: address,
		Sender: "monitor@sender.invalid", AlertReceivers: []string{"ops@recipient.invalid"},
	}})
	webhook := &stubNotifier{status: AlertNotifyFailed, err: "fixture unavailable"}
	notifier := &MultiChannelNotifier{channels: map[string]AlertNotifier{"email": email, "webhook": webhook}}
	rule := &localmodel.MonitorAlertRule{NotifyChannels: localmodel.NotifyChannelList{"email", "webhook"}}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	firing := alertEventFixture()
	first := notifier.NotifyContext(ctx, rule, firing)
	if first.Status != AlertNotifyFailed || len(first.DeliveredChannels) != 1 || first.DeliveredChannels[0] != "email" {
		t.Fatalf("partial SMTP delivery = %#v", first)
	}
	if count := len(received()); count != 1 {
		t.Fatalf("SMTP DATA after firing = %d, want 1", count)
	}
	firing.DeliveredChannels = localmodel.NotifyChannelList(first.DeliveredChannels)
	webhook.status, webhook.err = AlertNotifySent, ""
	if result := notifier.NotifyContext(ctx, rule, firing); result.Status != AlertNotifySent {
		t.Fatalf("retry = %#v", result)
	}
	if count := len(received()); count != 1 {
		t.Fatalf("SMTP DATA after webhook retry = %d, want still 1", count)
	}

	resolved := alertEventFixture()
	resolved.ID++
	resolved.Status = AlertEventResolved
	resolved.Value = 20
	resolved.Message = "cpu recovered below threshold"
	if result := notifier.NotifyContext(ctx, rule, resolved); result.Status != AlertNotifySent {
		t.Fatalf("resolved delivery = %#v", result)
	}
	messages := received()
	if len(messages) != 2 {
		t.Fatalf("SMTP DATA count = %d, want exactly firing + resolved", len(messages))
	}
	for i, event := range []*localmodel.MonitorAlertEvent{firing, resolved} {
		envelope := messages[i]
		if envelope.from != "<monitor@sender.invalid>" || envelope.to != "<ops@recipient.invalid>" {
			t.Fatalf("SMTP envelope[%d] = from %q to %q", i, envelope.from, envelope.to)
		}
		message, err := mail.ReadMessage(strings.NewReader(string(envelope.data)))
		if err != nil {
			t.Fatal(err)
		}
		subject, err := new(mime.WordDecoder).DecodeHeader(message.Header.Get("Subject"))
		if err != nil || !strings.Contains(subject, "Alert "+event.Status+": High CPU") {
			t.Fatalf("SMTP subject = %q, err=%v", subject, err)
		}
		body, err := io.ReadAll(message.Body)
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{"Rule: High CPU", "Status: " + event.Status, "Metric: system.cpu.used_percent", "Message: " + event.Message} {
			if !strings.Contains(string(body), want) {
				t.Errorf("SMTP body[%d] = %q, missing %q", i, body, want)
			}
		}
	}
	t.Log("loopback SMTP DATA received: firing=1, retry=0, resolved=1, total=2")
}
