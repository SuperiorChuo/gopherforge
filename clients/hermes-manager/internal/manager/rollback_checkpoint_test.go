package manager

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/go-admin-kit/clients/hermes-manager/internal/adapter"
	"github.com/go-admin-kit/clients/hermes-manager/internal/state"
)

func TestRollbackCheckpointFailurePreservesAppliedMetadata(t *testing.T) {
	desired := activeDesired(12)
	config := &state.Config{
		DeviceID: "TEST_ONLY_DEVICE", ServerURL: "http://127.0.0.1", PolicySigningPublicKey: "TEST_ONLY_KEY",
		AppliedPolicyRevision: 11, ConfigDigest: "old-applied-digest", HermesVersion: "v-old",
		UpdateInProgressArtifactID: desired.Hermes.ID, UpdateInProgressPolicyRevision: desired.Revision,
		UpdateInProgressVersion: desired.Hermes.Version, UpdatePreviousVersion: "v-old",
	}
	adp := &fakeAdapter{installedVer: "v-old", running: true, digest: "unapplied-new-digest",
		startErr: adapter.Coded(adapter.ErrCodeStartFailed, errors.New("new process failed"))}
	store, err := state.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var events []recordedEvent
	out := reconcile(context.Background(), adp, config, desired, "", false, collect(&events), func(code string) error {
		config.UpdateRollbackRequired = true
		config.UpdateRollbackErrorCode = code
		return errors.New("one checkpoint write failed")
	})
	if callIndex(adp.calls, "rollback") >= 0 {
		t.Fatal("rollback started before its checkpoint was saved")
	}
	applyOutcome(config, desired, out, time.Now())
	if err := store.SaveConfig(config); err != nil {
		t.Fatal(err)
	}
	config, err = store.LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if config.ConfigDigest != "old-applied-digest" || config.AppliedPolicyRevision != 11 {
		t.Fatalf("failed checkpoint persisted unapplied metadata: %+v", config)
	}
	adp.startErr = nil
	out = reconcile(context.Background(), adp, config, desired, "", false, collect(&events), func(string) error { return store.SaveConfig(config) })
	applyOutcome(config, desired, out, time.Now())
	if err := store.SaveConfig(config); err != nil {
		t.Fatal(err)
	}
	recovered, err := store.LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if recovered.ConfigDigest != "old-applied-digest" || recovered.HermesVersion != "v-old" || recovered.AppliedPolicyRevision != 11 || !out.UpdateQuarantined {
		t.Fatalf("recovered rollback metadata = %+v", recovered)
	}
}
