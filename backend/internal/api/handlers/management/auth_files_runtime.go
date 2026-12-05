package management

import (
	"errors"
	"net/url"
	"sort"
	"strings"

	"github.com/MoeForge/moego/json"
	"github.com/MoeForge/moego/ojson"
	"github.com/gin-gonic/gin"
	coreauth "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/auth"
)

func runtimeCredentialEntry(auth *coreauth.Auth) gin.H {
	authFileEntryMu.Lock()
	defer authFileEntryMu.Unlock()
	entry := buildAuthFileEntryLocked(auth, authFileQuotaContext{v8: true})
	entry["cooldowns"] = nil
	return entry
}

// UnpageCredentialListQuery requests the full, still-filtered list from a proxied
// core so Gateway-owned connections can be included before paging.
func UnpageCredentialListQuery(query url.Values) bool {
	if _, err := parseAuthFilesPagination(query); err != nil {
		return false
	}
	query.Del("page")
	query.Del("page_size")
	return true
}

// MergeRuntimeCredentialList adds a read-only connection to a successful list
// returned by the core. Other response fields and existing entries are preserved.
func MergeRuntimeCredentialList(raw []byte, originalQuery url.Values, external *coreauth.Auth) ([]byte, error) {
	var envelope map[string]json.RawMessage
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return nil, err
	}
	var files []json.RawMessage
	if len(envelope["files"]) == 0 || json.Unmarshal(envelope["files"], &files) != nil {
		return nil, errors.New("invalid CLIProxyAPI credential list")
	}
	pagination, err := parseAuthFilesPagination(originalQuery)
	if err != nil {
		return nil, err
	}
	name := strings.TrimSpace(originalQuery.Get("name"))
	index := strings.TrimSpace(originalQuery.Get("auth_index"))
	if matchesAuthFileLookup(external, name, index) && isAuthFileListable(external) {
		alreadyListed := false
		for _, row := range files {
			if ojson.GetBytesNoCopy(row, "id").String() == external.ID {
				alreadyListed = true
				break
			}
		}
		if !alreadyListed {
			entry, errMarshal := json.Marshal(runtimeCredentialEntry(external))
			if errMarshal != nil {
				return nil, errMarshal
			}
			files = append(files, entry)
			sort.SliceStable(files, func(i, j int) bool {
				return strings.ToLower(ojson.GetBytesNoCopy(files[i], "name").String()) <
					strings.ToLower(ojson.GetBytesNoCopy(files[j], "name").String())
			})
		}
	}
	if pagination.enabled {
		total := len(files)
		start, end := pagination.bounds(total)
		files = files[start:end]
		envelope["total"], _ = json.Marshal(total)
		envelope["page"], _ = json.Marshal(pagination.page)
		envelope["page_size"], _ = json.Marshal(pagination.pageSize)
		envelope["has_more"], _ = json.Marshal(end < total)
	}
	if files == nil {
		files = []json.RawMessage{}
	}
	envelope["files"], err = json.Marshal(files)
	if err != nil {
		return nil, err
	}
	return json.Marshal(envelope)
}
