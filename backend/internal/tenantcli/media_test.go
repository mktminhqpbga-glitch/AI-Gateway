package tenantcli

import (
	"bytes"
	"errors"
	"io"
	"testing"
	"time"

	"github.com/MoeForge/moego/json"
)

var samplePNG = []byte("\x89PNG\r\n\x1a\nsmall-test-image")

func TestMediaIsScopedToTheIssuingKeyAndExpires(t *testing.T) {
	store := openTest(t)
	user, owner, _ := seedTest(t, store)
	item, err := store.PutMedia(user.ID, owner.Key.ID, "", bytes.NewReader(samplePNG), MaxMediaReferenceBytes)
	if err != nil {
		t.Fatal(err)
	}
	_, file, err := store.GetMedia(user.ID, owner.Key.ID, item.ID)
	if err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(file)
	file.Close()
	if err != nil || !bytes.Equal(got, samplePNG) {
		t.Fatal("media bytes changed")
	}
	if _, file, err := store.GetMedia(user.ID, "different-key", item.ID); !errors.Is(err, ErrNotFound) || file != nil {
		t.Fatal("media leaked to another key")
	}
	if err := store.PruneMedia(time.Now().Add(73*time.Hour), MediaStorageLimit); err != nil {
		t.Fatal(err)
	}
	if _, file, err := store.GetMedia(user.ID, owner.Key.ID, item.ID); !errors.Is(err, ErrNotFound) || file != nil {
		t.Fatal("expired media is still accessible")
	}
}

func TestReferenceOwnershipCheckedBeforeJobReservation(t *testing.T) {
	store := openTest(t)
	user, owner, _ := seedTest(t, store)
	model := Model{ID: "image-edit", Label: "Image edit", Kind: "image", UpstreamModel: "grok-imagine-image", Provider: "xai", PoolID: "xai", MaxConcurrent: 1, PriceCredits: 1, PricingUnit: "request", MaxUnits: 1, Enabled: true}
	if err := store.UpsertModel(model); err != nil {
		t.Fatal(err)
	}
	if err := store.Grant(user.ID, model.ID, true); err != nil {
		t.Fatal(err)
	}
	item, err := store.PutMedia(user.ID, owner.Key.ID, "", bytes.NewReader(samplePNG), MaxMediaReferenceBytes)
	if err != nil {
		t.Fatal(err)
	}
	input, _ := json.Marshal(map[string]any{"prompt": "edit", "references": []string{item.ID}})
	job, err := store.Submit(owner, model.ID, "image", "edit", "image-reference-1", input)
	if err != nil || job.ID == "" {
		t.Fatalf("valid owned reference rejected: %v", err)
	}
	_, otherSecret, err := store.IssueKey(user.ID, 10, 60)
	if err != nil {
		t.Fatal(err)
	}
	other, err := store.Authenticate(otherSecret)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Submit(other, model.ID, "image", "edit", "image-reference-2", input); !errors.Is(err, ErrInvalid) {
		t.Fatalf("cross-key reference accepted: %v", err)
	}
}

func TestVideoReceiptResumesWithoutAnotherSubmission(t *testing.T) {
	store := openTest(t)
	user, owner, _ := seedTest(t, store)
	model := Model{ID: "xai-video", Label: "XAI video", Kind: "video", UpstreamModel: "grok-imagine-video", Provider: "xai", PoolID: "xai", MaxConcurrent: 1, PriceCredits: 1, PricingUnit: "request", MaxUnits: 1, Enabled: true}
	if err := store.UpsertModel(model); err != nil {
		t.Fatal(err)
	}
	if err := store.Grant(user.ID, model.ID, true); err != nil {
		t.Fatal(err)
	}
	job, err := store.Submit(owner, model.ID, "video", "generate", "video-receipt-1", []byte(`{"prompt":"animate"}`))
	if err != nil {
		t.Fatal(err)
	}
	claimed, err := store.Claim()
	if err != nil || claimed == nil || claimed.ID != job.ID {
		t.Fatalf("video was not claimed: %v", err)
	}
	if err := store.SaveVideoReceipt(job.ID, "upstream-123", "auth-123"); err != nil {
		t.Fatal(err)
	}
	if err := store.RestoreInterrupted(); err != nil {
		t.Fatal(err)
	}
	claimed, err = store.Claim()
	if err != nil || claimed == nil || claimed.ID != job.ID || claimed.UpstreamJobID != "upstream-123" || claimed.UpstreamAuthID != "auth-123" {
		t.Fatalf("receipt was not resumed: %+v %v", claimed, err)
	}
	if err := store.Finish(job.ID, "unknown", nil, 0, "upstream-123", "poll timeout"); err != nil {
		t.Fatal(err)
	}
	if err := store.RequeueVideoReconcile(job.ID); err != nil {
		t.Fatal(err)
	}
	claimed, err = store.Claim()
	if err != nil || claimed == nil || claimed.UpstreamJobID != "upstream-123" {
		t.Fatalf("reconciliation lost receipt: %+v %v", claimed, err)
	}
}
