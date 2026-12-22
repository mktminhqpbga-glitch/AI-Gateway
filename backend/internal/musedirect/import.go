package musedirect

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/router-for-me/CLIProxyAPI/v8/internal/tenantcli"
)

// Import is append-only. No running job or recovery receipt can silently
// switch to a different cookie, proxy or tenant. Never return raw decoder errors.
func (c *Client) Import(store *tenantcli.Store, key string, raw []byte) (int, error) {
	if c == nil || len(raw) > MaxBytes || !keyID.MatchString(key) || !store.CanImportMuse(key) {
		return 0, tenantcli.ErrForbidden
	}
	var batch []account
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&batch) != nil || d.Decode(new(any)) != io.EOF || len(batch) == 0 || len(batch) > MaxAccounts {
		return 0, invalidConfig
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.rows)+len(batch) > MaxAccounts {
		return 0, errors.New("Tối đa 256 tài khoản Muse")
	}
	if c.bun == "" {
		bun, err := exec.LookPath("bun")
		if err != nil || !filepath.IsAbs(bun) {
			return 0, errors.New("Thiếu Bun trong PATH")
		}
		c.bun = bun
	}
	for i := range batch {
		row := &batch[i]
		if row.Disabled || row.KeyID != "" && row.KeyID != key {
			return 0, fmt.Errorf("%w (dòng %d)", invalidConfig, i+1)
		}
		row.KeyID = key
	}
	rows := append(append([]account(nil), c.rows...), batch...)
	accounts, public, err := validateAccounts(rows)
	if err != nil {
		return 0, err
	}
	data, err := json.Marshal(rows)
	if err != nil || len(data) > MaxBytes {
		return 0, invalidConfig
	}
	if err = c.persist(data); err != nil {
		return 0, err
	}
	c.original, c.rows, c.accounts = data, rows, accounts
	store.ReplaceMuseAccounts(public)
	return len(batch), nil
}

func (c *Client) persist(data []byte) error {
	current, err := readAccounts(c.path)
	if err != nil || !bytes.Equal(current, c.original) {
		return tenantcli.ErrConflict
	}
	f, err := os.CreateTemp(filepath.Dir(c.path), ".muse-import-*")
	if err != nil {
		return tenantcli.ErrInvalid
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err != nil || closeErr != nil {
		return tenantcli.ErrInvalid
	}
	if current == nil {
		if os.Link(f.Name(), c.path) != nil {
			return tenantcli.ErrConflict
		}
	} else if os.Rename(f.Name(), c.path) != nil {
		return tenantcli.ErrInvalid
	}
	return nil
}
