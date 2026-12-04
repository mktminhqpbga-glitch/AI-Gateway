package management

import (
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/gin-gonic/gin"
)

var sourceCommitPattern = regexp.MustCompile(`^[a-f0-9]{40}$`)

type sourceUpdateStatus struct {
	Current string `json:"current"`
	Latest  string `json:"latest"`
	State   string `json:"state"`
	Branch  string `json:"branch,omitempty"`
	Reason  string `json:"reason,omitempty"`
}

func sourceUpdateDirectory(c *gin.Context) string {
	host, _, err := net.SplitHostPort(c.Request.RemoteAddr)
	if err != nil || !net.ParseIP(host).IsLoopback() {
		return ""
	}
	return os.Getenv("AI_GATEWAY_UPDATE_DIR")
}

func readSourceUpdateStatus(dir string) (sourceUpdateStatus, error) {
	var status sourceUpdateStatus
	data, err := os.ReadFile(filepath.Join(dir, "status.json"))
	if err == nil {
		err = json.Unmarshal(data, &status)
	}
	return status, err
}

// SourceUpdate exposes the state of an explicitly configured local supervisor.
func (h *Handler) SourceUpdate(c *gin.Context) {
	dir := sourceUpdateDirectory(c)
	if dir == "" {
		c.Status(http.StatusNotFound)
		return
	}
	c.Header("Cache-Control", "no-store")

	status, err := readSourceUpdateStatus(dir)
	if err != nil {
		c.Status(http.StatusServiceUnavailable)
		return
	}
	if c.Request.Method == http.MethodGet {
		if (status.State == "idle" || status.State == "failed") && status.Latest != status.Current && sourceCommitPattern.MatchString(status.Latest) {
			if pending, readErr := os.ReadFile(filepath.Join(dir, "request")); readErr == nil && strings.TrimSpace(string(pending)) == status.Latest {
				status.State, status.Reason = "queued", ""
			}
		}
		c.JSON(http.StatusOK, status)
		return
	}
	var request struct {
		Commit string `json:"commit"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 1024)
	if err := c.ShouldBindJSON(&request); err != nil || !sourceCommitPattern.MatchString(request.Commit) {
		c.Status(http.StatusBadRequest)
		return
	}
	if (status.State != "idle" && status.State != "failed") || request.Commit != status.Latest || request.Commit == status.Current {
		c.Status(http.StatusConflict)
		return
	}

	// Publish a completed request atomically, without overwriting a concurrent request.
	file, err := os.CreateTemp(dir, ".request-*")
	if err != nil {
		c.Status(http.StatusServiceUnavailable)
		return
	}
	defer os.Remove(file.Name())
	_, writeErr := file.WriteString(request.Commit + "\n")
	closeErr := file.Close()
	if writeErr != nil || closeErr != nil {
		c.Status(http.StatusServiceUnavailable)
		return
	}
	if err := os.Link(file.Name(), filepath.Join(dir, "request")); err != nil {
		if errors.Is(err, os.ErrExist) {
			c.Status(http.StatusConflict)
			return
		}
		c.Status(http.StatusServiceUnavailable)
		return
	}
	c.Status(http.StatusAccepted)
}
