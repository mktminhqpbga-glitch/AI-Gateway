package tenantcli

import (
	"context"
	"io"
	"net/http"

	"github.com/MoeForge/moego/json"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/httptransport"
	log "github.com/sirupsen/logrus"
	bolt "go.etcd.io/bbolt"
)

type Dispatch struct {
	At            string          `json:"at"`
	Method        string          `json:"method"`
	URL           string          `json:"url"`
	Status        int             `json:"status"`
	Body          json.RawMessage `json:"body,omitempty"`
	BodyTruncated bool            `json:"body_truncated,omitempty"`
}

type dispatchTransport struct {
	next  http.RoundTripper
	store *Store
	jobID string
}

func (t *dispatchTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	entry := Dispatch{At: timestamp(), Method: req.Method}
	safeURL := *req.URL
	safeURL.User, safeURL.RawQuery, safeURL.Fragment = nil, "", ""
	entry.URL = safeURL.String()
	resp, err := t.next.RoundTrip(req)
	if resp != nil {
		entry.Status = resp.StatusCode
	}
	// Request bodies may still be read asynchronously after RoundTrip returns.
	// Read a replay copy when available instead of inspecting the live body.
	if req.GetBody != nil {
		if body, bodyErr := req.GetBody(); bodyErr == nil {
			raw, readErr := io.ReadAll(io.LimitReader(body, 1_000_001))
			_ = body.Close()
			entry.BodyTruncated = len(raw) > 1_000_000
			if readErr == nil && !entry.BodyTruncated {
				entry.Body = redactStoredJSON(raw)
			}
		}
	}
	// The transport can finish a request asynchronously. The live body is passed
	// through unchanged and only replayable bodies are captured.
	if recordErr := t.store.recordDispatch(t.jobID, entry); recordErr != nil {
		log.WithError(recordErr).Warn("tenant dispatch recording failed")
	}
	return resp, err
}

func (s *Store) TraceContext(ctx context.Context, jobID string) context.Context {
	return httptransport.WithDecorator(ctx, func(next http.RoundTripper) http.RoundTripper {
		return &dispatchTransport{next: next, store: s, jobID: jobID}
	})
}

func (s *Store) recordDispatch(jobID string, entry Dispatch) error {
	return s.db.Update(func(tx *bolt.Tx) error {
		j, err := load[Job](tx, "jobs", []byte(jobID))
		if err != nil {
			return err
		}
		if j.ArchiveExpired {
			return nil
		}
		// Keep a bounded retry history. Every entry comes from an actual HTTP call.
		if len(j.Dispatches) >= 20 {
			j.Dispatches = j.Dispatches[1:]
		}
		j.Dispatches = append(j.Dispatches, entry)
		return save(tx, "jobs", []byte(jobID), j)
	})
}
