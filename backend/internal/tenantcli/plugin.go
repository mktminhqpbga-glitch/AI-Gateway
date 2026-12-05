package tenantcli

import (
	"strings"

	bolt "go.etcd.io/bbolt"
)

type PluginModel struct {
	ID                  string   `json:"id"`
	Kind                string   `json:"kind"`
	UpstreamModel       string   `json:"upstream_model"`
	PoolID              string   `json:"pool_id"`
	Actions             []string `json:"actions"`
	AcceptedMIMETypes   []string `json:"accepted_mime_types"`
	Roles               []string `json:"roles"`
	MaxReferences       int64    `json:"max_references"`
	MaxConcurrent       int64    `json:"max_concurrent"`
	AsyncJobs           bool     `json:"async_jobs"`
	Polling             bool     `json:"polling"`
	SupportsCancel      bool     `json:"supports_cancel"`
	SupportsIdempotency bool     `json:"supports_idempotency"`
}
type PluginManifest struct {
	ManifestVersion string        `json:"manifest_version"`
	ID              string        `json:"id"`
	Version         string        `json:"version"`
	Engine          string        `json:"engine"`
	Provider        string        `json:"provider"`
	Description     string        `json:"description"`
	Models          []PluginModel `json:"models"`
}
type Plugin struct {
	ID        string         `json:"id"`
	Version   string         `json:"version"`
	Status    string         `json:"status"`
	Manifest  PluginManifest `json:"manifest"`
	CreatedAt string         `json:"created_at"`
}

func ValidManifest(m PluginManifest) bool {
	if m.ManifestVersion != "0.1" || !validSlug(m.ID) || !validSlug(m.Provider) ||
		m.Version == "" || len(m.Version) > 50 || len(m.Description) > 1500 || len(m.Models) == 0 || len(m.Models) > 32 {
		return false
	}
	if m.Engine != "cliproxyapi" && m.Engine != "custom-http" && m.Engine != "local" {
		return false
	}
	seen := map[string]bool{}
	for _, model := range m.Models {
		if !validSlug(model.ID) || !validSlug(model.PoolID) || model.UpstreamModel == "" || len(model.UpstreamModel) > 180 ||
			seen[model.ID] || model.MaxConcurrent < 1 || model.MaxConcurrent > 128 || model.MaxReferences < 0 || model.MaxReferences > 8 ||
			len(model.Actions) == 0 || len(model.Actions) > 2 || len(model.Roles) > 6 || len(model.AcceptedMIMETypes) > 16 {
			return false
		}
		seen[model.ID] = true
		if model.Kind != "text" && model.Kind != "image" && model.Kind != "video" && model.Kind != "voice" {
			return false
		}
		for _, action := range model.Actions {
			if action != "generate" && action != "edit" {
				return false
			}
			if action == "edit" && model.Kind != "image" {
				return false
			}
		}
		for _, mime := range model.AcceptedMIMETypes {
			if mime != "image/png" && mime != "image/jpeg" && mime != "image/webp" && mime != "video/mp4" &&
				mime != "video/webm" && mime != "audio/mpeg" && mime != "audio/wav" && mime != "text/plain" && mime != "application/pdf" {
				return false
			}
		}
		for _, role := range model.Roles {
			if role != "reference" && role != "first_frame" && role != "last_frame" && role != "source_audio" &&
				role != "source_video" && role != "document" {
				return false
			}
		}
		if model.MaxReferences == 0 && len(model.AcceptedMIMETypes) > 0 {
			return false
		}
		if model.Polling && !model.AsyncJobs {
			return false
		}
	}
	return true
}
func (s *Store) Plugins() ([]Plugin, error) {
	var out []Plugin
	e := s.db.View(func(tx *bolt.Tx) error { var err error; out, err = list[Plugin](tx, "plugins"); return err })
	return out, e
}
func (s *Store) RegisterPlugin(manifest PluginManifest) (Plugin, error) {
	if !ValidManifest(manifest) {
		return Plugin{}, ErrInvalid
	}
	p := Plugin{ID: manifest.ID, Version: manifest.Version, Status: "registered", Manifest: manifest, CreatedAt: timestamp()}
	e := s.db.Update(func(tx *bolt.Tx) error {
		if tx.Bucket([]byte("plugins")).Get([]byte(p.ID)) != nil {
			return ErrConflict
		}
		for _, entry := range manifest.Models {
			if tx.Bucket([]byte("models")).Get([]byte(entry.ID)) != nil {
				return ErrConflict
			}
		}
		// Atomic registration; no external plugin code is loaded or executed.
		if e := save(tx, "plugins", []byte(p.ID), p); e != nil {
			return e
		}
		for _, entry := range manifest.Models {
			m := Model{ID: entry.ID, Label: entry.ID, Kind: entry.Kind, Provider: manifest.Provider, UpstreamModel: entry.UpstreamModel,
				PoolID: entry.PoolID, MaxConcurrent: entry.MaxConcurrent, PricingUnit: "request", MaxUnits: 1, Enabled: false,
				InputMIMEs: entry.AcceptedMIMETypes}
			if e := save(tx, "models", []byte(m.ID), m); e != nil {
				return e
			}
		}
		return nil
	})
	return p, e
}
func (s *Store) ApprovePlugin(pluginID string) (Plugin, error) {
	var result Plugin
	e := s.db.Update(func(tx *bolt.Tx) error {
		p, e := load[Plugin](tx, "plugins", []byte(pluginID))
		if e != nil {
			return e
		}
		if p.Status != "registered" || p.Manifest.Engine != "cliproxyapi" {
			return ErrConflict
		}
		p.Status = "approved"
		result = p
		return save(tx, "plugins", []byte(pluginID), p)
	})
	return result, e
}
func (s *Store) DisablePlugin(pluginID string) (Plugin, error) {
	var result Plugin
	e := s.db.Update(func(tx *bolt.Tx) error {
		p, e := load[Plugin](tx, "plugins", []byte(pluginID))
		if e != nil {
			return e
		}
		p.Status = "disabled"
		result = p
		for _, entry := range p.Manifest.Models {
			m, e := load[Model](tx, "models", []byte(entry.ID))
			if e == nil {
				m.Enabled = false
				if e = save(tx, "models", []byte(m.ID), m); e != nil {
					return e
				}
				if e = releaseQueued(tx, "", "", m.ID, "Plugin disabled before upstream submission"); e != nil {
					return e
				}
			}
		}
		return save(tx, "plugins", []byte(pluginID), p)
	})
	return result, e
}
func (s *Store) pluginModelGuard(tx *bolt.Tx, m Model) error {
	plugins, err := list[Plugin](tx, "plugins")
	if err != nil {
		return err
	}
	for _, p := range plugins {
		for _, declared := range p.Manifest.Models {
			if m.ID != declared.ID {
				continue
			}
			if m.Enabled && p.Status != "approved" {
				return ErrForbidden
			}
			if m.Provider != p.Manifest.Provider || m.UpstreamModel != declared.UpstreamModel ||
				m.PoolID != declared.PoolID || m.MaxConcurrent != declared.MaxConcurrent {
				return ErrForbidden
			}
			if len(m.InputMIMEs) > len(declared.AcceptedMIMETypes) {
				return ErrForbidden
			}
			for _, mime := range m.InputMIMEs {
				allowed := false
				for _, candidate := range declared.AcceptedMIMETypes {
					if strings.EqualFold(mime, candidate) {
						allowed = true
						break
					}
				}
				if !allowed {
					return ErrForbidden
				}
			}
		}
	}
	return nil
}
