package tenantcli

import (
	"bytes"
	"fmt"
	"time"

	"github.com/MoeForge/moego/json"
	"github.com/gin-gonic/gin"
	bolt "go.etcd.io/bbolt"
)

func (s *Store) projectFrame(k, pid string) ([]byte, error) {
	var raw []byte
	err := s.db.View(func(tx *bolt.Tx) error {
		if _, e := projectOwner(tx, k); e != nil {
			return e
		}
		p, e := projectFor(tx, k, pid)
		if e != nil {
			return e
		}
		jobs := map[string]gin.H{}
		if p.Run != nil {
			for node, jid := range p.Run.Jobs {
				j, e := load[Job](tx, "jobs", []byte(jid))
				if e != nil || j.KeyID != k {
					return ErrNotFound
				}
				jobs[node] = gin.H{"id": j.ID, "status": j.Status, "employee_id": j.EmployeeID, "charged_credits": j.Charged, "reserved_credits": j.Reserved, "error": j.Error}
			}
		}
		raw, e = json.Marshal(gin.H{"version": p.Version, "run": p.Run, "next": p.Next, "jobs": jobs})
		return e
	})
	return raw, err
}
func (a *API) projectRoutes(g *gin.RouterGroup) {
	g.GET("/projects", func(c *gin.Context) {
		items := []gin.H{}
		k := a.id(c).Key.ID
		e := a.Store.db.View(func(tx *bolt.Tx) error {
			b := tx.Bucket([]byte(projectBucket))
			if b == nil {
				return nil
			}
			prefix := key(k, "")
			cur := b.Cursor()
			for row, raw := cur.Seek(prefix); bytes.HasPrefix(row, prefix); row, raw = cur.Next() {
				var p Project
				if err := json.Unmarshal(raw, &p); err != nil {
					return err
				}
				items = append(items, gin.H{"id": p.ID, "name": p.Name, "version": p.Version, "next": p.Next, "active": activeProject(p)})
			}
			return nil
		})
		if e != nil {
			sendError(c, e)
			return
		}
		c.Header("Cache-Control", "no-store")
		c.JSON(200, gin.H{"data": items})
	})
	g.GET("/projects/:project", func(c *gin.Context) {
		var p Project
		e := a.Store.db.View(func(tx *bolt.Tx) error {
			var err error
			p, err = projectFor(tx, a.id(c).Key.ID, c.Param("project"))
			return err
		})
		if e != nil {
			sendError(c, e)
			return
		}
		c.Header("Cache-Control", "no-store")
		c.JSON(200, p)
	})
	g.PUT("/projects/:project", func(c *gin.Context) {
		if !a.rateLimit(c) {
			return
		}
		var p ProjectSpec
		if !boundedBodyJSON(c, &p, 256000) {
			return
		}
		if p.ID != c.Param("project") {
			sendError(c, ErrInvalid)
			return
		}
		saved, err := a.Store.saveProject(a.id(c).Key.ID, p)
		if err != nil {
			sendError(c, err)
			return
		}
		c.JSON(200, saved)
	})
	g.POST("/projects/:project/:action", func(c *gin.Context) {
		var body struct {
			Version int64    `json:"version"`
			Members []string `json:"members"`
			Message string   `json:"message"`
		}
		if !boundedBodyJSON(c, &body, 16384) {
			return
		}
		action := c.Param("action")
		if action == "continue" {
			if !a.rateLimit(c) {
				return
			}
			p, e := a.Store.continueDiscussion(a.id(c).Key.ID, c.Param("project"), body.Version, body.Message, body.Members)
			if e != nil {
				sendError(c, e)
				return
			}
			c.JSON(200, p)
			return
		}
		if action != "start" && action != "stop" && action != "delete" {
			sendError(c, ErrInvalid)
			return
		}
		if action == "start" && !a.rateLimit(c) {
			return
		}
		p, e := a.Store.changeProject(a.id(c).Key.ID, c.Param("project"), body.Version, action, time.Now().UTC())
		if e != nil {
			sendError(c, e)
			return
		}
		if action == "stop" && p.Run != nil {
			for _, jid := range p.Run.Jobs {
				_, _ = a.Store.CancelQueuedForKey(a.id(c).User.ID, a.id(c).Key.ID, jid)
			}
		}
		c.JSON(200, p)
	})
	g.GET("/projects/:project/events", func(c *gin.Context) {
		k, pid := a.id(c).Key.ID, c.Param("project")
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		timer := time.NewTimer(45 * time.Second)
		defer timer.Stop()
		var before string
		for {
			raw, e := a.Store.projectFrame(k, pid)
			if e != nil {
				if before == "" {
					sendError(c, e)
				}
				return
			}
			if before == "" {
				c.Header("Content-Type", "text/event-stream")
				c.Header("Cache-Control", "no-cache, no-store")
				c.Header("X-Accel-Buffering", "no")
			}
			if string(raw) != before {
				if _, e = fmt.Fprintf(c.Writer, "data: %s\n\n", raw); e != nil {
					return
				}
				before = string(raw)
				c.Writer.Flush()
			}
			select {
			case <-a.stopCh:
				return
			case <-c.Request.Context().Done():
				return
			case <-timer.C:
				return
			case <-ticker.C:
			}
		}
	})
}
