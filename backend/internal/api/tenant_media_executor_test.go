package api

import (
	"bytes"
	"encoding/base64"
	"strings"
	"testing"

	"github.com/MoeForge/moego/json"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/tenantcli"
)

func TestTenantMediaOutputUsesScopedFileInsteadOfStoredBase64(t *testing.T) {
	store, err := tenantcli.Open(t.TempDir() + "/tenants.db")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	image := []byte("\x89PNG\r\n\x1a\nfixture")
	user, err := store.CreateUser("Customer", 100)
	if err != nil {
		t.Fatal(err)
	}
	key, _, err := store.IssueKey(user.ID, 100, 60)
	if err != nil {
		t.Fatal(err)
	}
	job := tenantcli.Job{ID: "task-1", UserID: user.ID, KeyID: key.ID}
	raw, _ := json.Marshal(map[string]any{"data": []any{map[string]any{"b64_json": base64.StdEncoding.EncodeToString(image)}}})
	out, count, err := tenantSaveImageOutput(store, job, raw)
	if err != nil || count != 1 || bytes.Contains(out, []byte("b64_json")) {
		t.Fatalf("image was not externalized: %s %v", out, err)
	}
	var result struct {
		Data []struct {
			MediaID string `json:"media_id"`
		} `json:"data"`
	}
	if json.Unmarshal(out, &result) != nil || len(result.Data) != 1 {
		t.Fatal("media receipt missing")
	}
	_, file, err := store.GetMedia(user.ID, key.ID, result.Data[0].MediaID)
	if err != nil {
		t.Fatal(err)
	}
	file.Close()
	if _, file, err := store.GetMedia(user.ID, "another-key", result.Data[0].MediaID); err == nil || file != nil {
		t.Fatal("media accessible with wrong key")
	}
	payload := map[string]any{"references": []any{result.Data[0].MediaID}}
	job.Kind, job.Action = "image", "edit"
	if err := tenantReferenceData(store, job, payload); err != nil {
		t.Fatal(err)
	}
	images, ok := payload["images"].([]any)
	if !ok || len(images) != 1 || !strings.HasPrefix(images[0].(map[string]any)["image_url"].(string), "data:image/png;base64,") {
		t.Fatal("reference was not converted to the image handler format")
	}
}
