package tenantcli

import (
	"fmt"
	"strings"

	"github.com/MoeForge/moego/json"
	"github.com/gin-gonic/gin"
	bolt "go.etcd.io/bbolt"
)

// Skills and memory are plain text. Profiles cannot install code or grant access.
type Employee struct {
	ID       string `json:"id"`
	Identity string `json:"identity"`
	Soul     string `json:"soul"`
	Memory   string `json:"memory"`
	Skills   string `json:"skills"`
	Model    string `json:"model"`
	Project  string `json:"project"`
	Budget   int64  `json:"budget"`
}
type Team struct {
	Version   int64      `json:"version"`
	Knowledge string     `json:"knowledge"`
	Members   []Employee `json:"members"`
}

const teams = "employee_teams"

func teamFor(tx *bolt.Tx, keyID string) (Team, error) {
	if tx.Bucket([]byte(teams)) == nil || tx.Bucket([]byte(teams)).Get([]byte(keyID)) == nil {
		return Team{Members: []Employee{}}, nil
	}
	return load[Team](tx, teams, []byte(keyID))
}

func (s *Store) saveTeam(i *Identity, t Team) error {
	if len(t.Members) > 50 || len(t.Knowledge) > 8000 {
		return ErrInvalid
	}
	return s.db.Update(func(tx *bolt.Tx) error {
		k, err := load[APIKey](tx, "keys", []byte(i.Key.ID))
		if err != nil || !keyActive(k) || k.UserID != i.User.ID {
			return ErrUnauthorized
		}
		current, err := teamFor(tx, k.ID)
		if err != nil {
			return err
		}
		if current.Version != t.Version {
			return ErrConflict
		}
		seen := map[string]bool{}
		for _, m := range t.Members {
			if !validSlug(m.ID) || seen[m.ID] || strings.TrimSpace(m.Identity) == "" || len(m.Identity) > 200 || len(m.Project) > 200 ||
				len(m.Memory)+len(m.Soul)+len(m.Skills) > 8000 || m.Budget < 0 || m.Budget > 1e12 {
				return ErrInvalid
			}
			if !keyCanUse(tx, k, m.Model) {
				return ErrForbidden
			}
			seen[m.ID] = true
		}
		t.Version++
		if _, err := tx.CreateBucketIfNotExists([]byte(teams)); err != nil {
			return err
		}
		if t.Members == nil {
			t.Members = []Employee{}
		}
		return save(tx, teams, []byte(k.ID), t)
	})
}

func employeePrompt(tx *bolt.Tx, keyID, employee, model string, p map[string]json.RawMessage) (Employee, []byte, error) {
	t, err := teamFor(tx, keyID)
	if err != nil {
		return Employee{}, nil, err
	}
	for _, m := range t.Members {
		if m.ID != employee || m.Model != model {
			continue
		}
		var prompt string
		if p["messages"] != nil || json.Unmarshal(p["prompt"], &prompt) != nil || strings.TrimSpace(prompt) == "" {
			return m, nil, ErrInvalid
		}
		full := fmt.Sprintf("Nhân viên %s\nDự án %s\nPhong cách\n%s\nKỹ năng\n%s\nGhi nhớ\n%s\nTài liệu chung\n%s\nNhiệm vụ\n%s", m.Identity, m.Project, m.Soul, m.Skills, m.Memory, t.Knowledge, prompt)
		if len(full) > 16000 {
			return m, nil, ErrInvalid
		}
		p["prompt"], err = json.Marshal(full)
		if err != nil {
			return m, nil, err
		}
		data, err := json.Marshal(p)
		return m, data, err
	}
	return Employee{}, nil, ErrForbidden
}

func (a *API) teamRoutes(g *gin.RouterGroup) {
	g.GET("/team", func(c *gin.Context) {
		var t Team
		err := a.Store.db.View(func(tx *bolt.Tx) error {
			var err error
			t, err = teamFor(tx, a.id(c).Key.ID)
			return err
		})
		if err != nil {
			sendError(c, err)
			return
		}
		c.Header("Cache-Control", "no-store")
		c.JSON(200, t)
	})
	g.PUT("/team", func(c *gin.Context) {
		if !a.rateLimit(c) {
			return
		}
		var t Team
		if !boundedBodyJSON(c, &t, 512000) {
			return
		}
		if err := a.Store.saveTeam(a.id(c), t); err != nil {
			sendError(c, err)
			return
		}
		c.JSON(200, gin.H{"version": t.Version + 1})
	})
}
