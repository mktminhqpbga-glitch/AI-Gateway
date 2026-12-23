package tenantcli

import (
	"bytes"
	"strings"

	"github.com/MoeForge/moego/json"
	"github.com/gin-gonic/gin"
	bolt "go.etcd.io/bbolt"
)

const conversations = "conversations_v1"

// Only metadata and receipt IDs live outside the normal task retention policy.
type conversation struct {
	ID      string   `json:"id"`
	Title   string   `json:"title"`
	Project string   `json:"project"`
	Pinned  bool     `json:"pinned"`
	Trash   bool     `json:"trash"`
	Model   string   `json:"model,omitempty"`
	Account string   `json:"account"`
	Updated string   `json:"updated"`
	Version int      `json:"version"`
	Jobs    []string `json:"jobs,omitempty"`
}

func threadFor(tx *bolt.Tx, k, id string) (conversation, error) {
	if len(id) != 32 || tx.Bucket([]byte(conversations)) == nil {
		return conversation{}, ErrNotFound
	}
	return load[conversation](tx, conversations, key(k, id))
}

func (s *Store) changeThread(k, idParam string, patch conversation) (conversation, error) {
	var room conversation
	err := s.db.Update(func(tx *bolt.Tx) error {
		if _, err := projectOwner(tx, k); err != nil {
			return err
		}
		if strings.TrimSpace(patch.Title) == "" || len(patch.Title) > 400 || len(patch.Project) > 160 {
			return ErrInvalid
		}
		if idParam == "" {
			b, err := tx.CreateBucketIfNotExists([]byte(conversations))
			if err != nil {
				return err
			}
			prefix := key(k, "")
			cur := b.Cursor()
			count := 0
			for row, _ := cur.Seek(prefix); bytes.HasPrefix(row, prefix); row, _ = cur.Next() {
				count++
				if count >= 500 {
					return ErrStorageCapacity
				}
			}
			room.ID = id()
			if patch.Model != "" {
				owner, err := projectOwner(tx, k)
				if err != nil {
					return err
				}
				m, err := load[Model](tx, routeBucket(owner.Key), []byte(patch.Model))
				if err != nil || !m.Enabled || !keyCanUse(tx, owner.Key, m.ID) || (patch.Account != "" && m.Provider != MuseProvider) || (m.Provider == MuseProvider && !s.HasMuseKey(k)) {
					return ErrForbidden
				}
				room.Model = m.ID
			}
			if patch.Account != "" {
				for _, a := range s.MuseSnapshot() {
					if a.KeyID == k && a.ID == patch.Account {
						room.Account = a.ID
						break
					}
				}
				if room.Account == "" {
					return ErrForbidden
				}
			}
		} else {
			var err error
			room, err = threadFor(tx, k, idParam)
			if err != nil {
				return err
			}
			if patch.Version != room.Version {
				return ErrConflict
			}
		}
		room.Title, room.Project, room.Pinned, room.Trash = strings.TrimSpace(patch.Title), strings.TrimSpace(patch.Project), patch.Pinned, patch.Trash
		room.Updated = timestamp()
		room.Version++
		return save(tx, conversations, key(k, room.ID), room)
	})
	return room, err
}

// Called inside the same write transaction as quota reservation and idempotency.
func bindThread(thread, brief string) func(*bolt.Tx, *Job) error {
	return func(tx *bolt.Tx, j *Job) error {
		r, err := threadFor(tx, j.KeyID, thread)
		if err != nil {
			return err
		}
		if r.Trash || len(r.Jobs) >= 100 || len(brief) > 16000 || strings.TrimSpace(brief) == "" {
			return ErrInvalid
		}
		j.Thread, j.Brief = thread, brief
		for n := len(r.Jobs) - 1; n >= 0; n-- {
			prev, e := load[Job](tx, "jobs", []byte(r.Jobs[n]))
			if e != nil || prev.KeyID != j.KeyID || prev.Thread != thread {
				return ErrNotFound
			}
			if !taskCanExpire(prev) {
				return ErrConflict
			}
			if j.Snapshot.Provider != MuseProvider {
				break
			}
			if prev.Status == "cancelled" || prev.MuseTurn == 0 || prev.UpstreamJobID == "" {
				continue
			}
			// A failed dispatch may still have advanced the remote history. Never guess.
			if prev.Status != "completed" {
				return ErrConflict
			}
			j.MuseTurn = prev.MuseTurn
			j.UpstreamJobID = prev.UpstreamJobID
			break
		}
		if j.Snapshot.Provider == MuseProvider {
			j.UpstreamAuthID = r.Account
			j.MuseTurn++
		}
		if j.EmployeeID == "" {
			r.Model = j.ModelID
		}
		r.Jobs = append(r.Jobs, j.ID)
		r.Updated = timestamp()
		r.Version++
		return save(tx, conversations, key(j.KeyID, r.ID), r)
	}
}

func (a *API) conversationRoutes(g *gin.RouterGroup) {
	g.GET("/conversations", func(c *gin.Context) {
		k := a.id(c).Key.ID
		rooms := []conversation{}
		err := a.Store.db.View(func(tx *bolt.Tx) error {
			b := tx.Bucket([]byte(conversations))
			if b == nil {
				return nil
			}
			prefix := key(k, "")
			cur := b.Cursor()
			for row, v := cur.Seek(prefix); bytes.HasPrefix(row, prefix); row, v = cur.Next() {
				var r conversation
				if err := json.Unmarshal(v, &r); err != nil {
					return err
				}
				r.Jobs = nil
				rooms = append(rooms, r)
			}
			return nil
		})
		if err != nil {
			sendError(c, err)
			return
		}
		usage, err := a.Store.MuseReport()
		if err != nil {
			sendError(c, err)
			return
		}
		accounts := []MuseUsage{}
		for _, u := range usage {
			if u.KeyID == k {
				u.KeyID = ""
				accounts = append(accounts, u)
			}
		}
		c.Header("Cache-Control", "no-store")
		c.JSON(200, gin.H{"data": rooms, "accounts": accounts})
	})
	edit := func(c *gin.Context) {
		var patch conversation
		if !bodyJSON(c, &patch) {
			return
		}
		r, e := a.Store.changeThread(a.id(c).Key.ID, c.Param("room"), patch)
		if e != nil {
			sendError(c, e)
			return
		}
		r.Jobs = nil
		c.Header("Cache-Control", "no-store")
		c.JSON(200, r)
	}
	g.POST("/conversations", edit)
	g.PUT("/conversations/:room", edit)
	g.GET("/conversations/:room", func(c *gin.Context) {
		k := a.id(c).Key.ID
		var r conversation
		items := []gin.H{}
		err := a.Store.db.View(func(tx *bolt.Tx) error {
			var e error
			r, e = threadFor(tx, k, c.Param("room"))
			if e != nil {
				return e
			}
			for _, jid := range r.Jobs {
				j, err := load[Job](tx, "jobs", []byte(jid))
				if err != nil || j.KeyID != k || j.Thread != r.ID {
					return ErrNotFound
				}
				entry := publicJob(j)
				entry["prompt"] = j.Brief
				entry["employee"] = j.EmployeeID
				var refs struct {
					References []string `json:"references"`
					Source     string   `json:"source_media_id"`
				}
				if json.Unmarshal(j.Input, &refs) == nil {
					entry["references"] = refs.References
					entry["source"] = refs.Source
				}
				items = append(items, entry)
			}
			return nil
		})
		if err != nil {
			sendError(c, err)
			return
		}
		r.Jobs = nil
		c.Header("Cache-Control", "no-store")
		c.JSON(200, gin.H{"room": r, "turns": items})
	})
}
