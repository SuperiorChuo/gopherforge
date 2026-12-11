package system

import "testing"

func TestVerifyWebhookSignature(t *testing.T) {
	payload := `{"event_id":"audit_1_42","action":"update"}`
	secret := "whsec_unit_test_secret"
	ts := int64(1735689600)

	generated := VerifyWebhookSignature(WebhookSignatureCheckRequest{
		Secret:    secret,
		Timestamp: ts,
		Payload:   payload,
	})
	if !generated.Valid || generated.SignatureProvided {
		t.Fatalf("unexpected generate result: %+v", generated)
	}
	if generated.ExpectedSignature == "" || generated.Headers["X-GAK-Signature"] != generated.ExpectedSignature {
		t.Fatalf("missing expected signature header: %+v", generated)
	}

	ok := VerifyWebhookSignature(WebhookSignatureCheckRequest{
		Secret:    secret,
		Timestamp: ts,
		Payload:   payload,
		Signature: generated.ExpectedSignature,
	})
	if !ok.Valid || !ok.SignatureProvided {
		t.Fatalf("expected valid signature match, got %+v", ok)
	}

	bad := VerifyWebhookSignature(WebhookSignatureCheckRequest{
		Secret:    secret,
		Timestamp: ts,
		Payload:   payload,
		Signature: "v1=0000000000000000000000000000000000000000000000000000000000000000",
	})
	if bad.Valid || !bad.SignatureProvided {
		t.Fatalf("expected invalid signature mismatch, got %+v", bad)
	}
}
