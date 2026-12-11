package esl

import "testing"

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
	}

	badPassClient := New("127.0.0.1", "8021", "pass\n\napi hupall")
	if _, err := badPassClient.API("status"); err == nil {
		t.Fatal("client with newline in password succeeded, want rejection")
	}
}
