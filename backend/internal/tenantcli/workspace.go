package tenantcli

import (
	"context"
	"strings"

	"github.com/gin-gonic/gin"
	bolt "go.etcd.io/bbolt"
)

// The local management console has its own history. Its internal owner has no
// bearer credential, vault entry or grants on customer routes.
const workspaceCatalog = "management_chat_models_v1"

var workspaceKey = hashed("management-chat-key-v1")[:32]
var workspaceUser = hashed("management-chat-user-v1")[:32]

func routeBucket(k APIKey) string {
	if k.ID == workspaceKey && k.UserID == workspaceUser {
		return workspaceCatalog
	}
	return "models"
}

func (s *Store) syncWorkspace(models []Model) error {
	return s.db.Update(func(tx *bolt.Tx) error {
		if tx.Bucket([]byte(workspaceCatalog)) == nil {
			if _, e := tx.CreateBucket([]byte(workspaceCatalog)); e != nil {
				return e
			}
			u := User{ID: workspaceUser, Name: "AI Gateway · Chat", Status: "active", CreatedAt: timestamp()}
			k := APIKey{ID: workspaceKey, UserID: u.ID, Scoped: true, Name: u.Name, Prefix: "Gateway", Status: "active", RequestsPerMinute: 60}
			if e := save(tx, "users", []byte(u.ID), u); e != nil {
				return e
			}
			if e := save(tx, "keys", []byte(k.ID), k); e != nil {
				return e
			}
		}
		owner, e := projectOwner(tx, workspaceKey)
		if e != nil || owner.User.ID != workspaceUser || owner.Key.Hash != "" {
			return ErrForbidden
		}
		old, e := list[Model](tx, workspaceCatalog)
		if e != nil {
			return e
		}
		seen := make(map[string]bool)
		for _, m := range models {
			if strings.TrimSpace(m.UpstreamModel) == "" || len(m.UpstreamModel) > 512 {
				continue
			}
			m.ID = "gw-" + m.Kind + "-" + hashed(m.Provider + "\x00" + m.UpstreamModel)[:24]
			m.Label, m.PoolID = m.UpstreamModel, m.ID
			m.MaxConcurrent, m.MaxUnits, m.PricingUnit, m.Enabled = 1, 1, "request", true
			if !validModel(m) {
				return ErrInvalid
			}
			seen[m.ID] = true
			if e := save(tx, workspaceCatalog, []byte(m.ID), m); e != nil {
				return e
			}
		}
		for _, m := range old {
			if !seen[m.ID] {
				if e := releaseQueued(tx, workspaceUser, workspaceKey, m.ID, "Model disconnected"); e != nil {
					return e
				}
				if e := tx.Bucket([]byte(workspaceCatalog)).Delete([]byte(m.ID)); e != nil {
					return e
				}
			}
		}
		return nil
	})
}

// WorkspaceRoutes must be mounted behind the existing management middleware.
// No model, identity or upstream destination is accepted from the browser.
func (a *API) WorkspaceRoutes(g *gin.RouterGroup, catalog func(context.Context) ([]Model, error)) {
	g.POST("/open", func(c *gin.Context) {
		models, err := catalog(c.Request.Context())
		if err != nil {
			c.AbortWithStatus(503)
			return
		}
		if err := a.Store.syncWorkspace(models); err != nil {
			sendError(c, err)
			return
		}
		c.Status(204)
	})
	g.Use(a.clientAudit(), func(c *gin.Context) {
		var owner *Identity
		err := a.Store.db.View(func(tx *bolt.Tx) error {
			if tx.Bucket([]byte(workspaceCatalog)) == nil {
				return ErrForbidden
			}
			var e error
			owner, e = projectOwner(tx, workspaceKey)
			return e
		})
		if err != nil || owner.User.ID != workspaceUser || owner.Key.Hash != "" {
			sendError(c, ErrForbidden)
			return
		}
		c.Set("tenant-identity", owner)
		c.Next()
	})
	a.chatRoutes(g)
}
