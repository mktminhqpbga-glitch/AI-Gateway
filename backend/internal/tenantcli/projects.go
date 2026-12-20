package tenantcli

import (
	"bytes"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/MoeForge/moego/json"
	bolt "go.etcd.io/bbolt"
)

const projectBucket = "ai_projects"

type FlowNode struct {
	ID         string   `json:"id"`
	Employee   string   `json:"employee"`
	Task       string   `json:"task"`
	After      []string `json:"after"`
	X          int      `json:"x"`
	Y          int      `json:"y"`
	Source     string   `json:"source,omitempty"`
	References []string `json:"references,omitempty"`
}
type ProjectSpec struct {
	ID        string     `json:"id"`
	Version   int64      `json:"version"`
	Name      string     `json:"name"`
	Knowledge string     `json:"knowledge"`
	Nodes     []FlowNode `json:"nodes"`
	Next      string     `json:"next"`
	Every     int64      `json:"every_minutes"`
}
type ProjectRun struct {
	ID      string            `json:"id"`
	Started string            `json:"started"`
	State   string            `json:"state"`
	Jobs    map[string]string `json:"jobs"`
	Problem string            `json:"problem,omitempty"`
}
type Project struct {
	ProjectSpec
	TeamVersion int64        `json:"team_version"`
	Run         *ProjectRun  `json:"run,omitempty"`
	History     []ProjectRun `json:"history,omitempty"`
}

func projectOwner(tx *bolt.Tx, keyID string) (*Identity, error) {
	k, e := load[APIKey](tx, "keys", []byte(keyID))
	if e != nil || !keyActive(k) {
		return nil, ErrUnauthorized
	}
	u, e := load[User](tx, "users", []byte(k.UserID))
	if e != nil || u.Status != "active" {
		return nil, ErrUnauthorized
	}
	return &Identity{User: u, Key: k}, nil
}
func projectFor(tx *bolt.Tx, k, id string) (Project, error) {
	if tx.Bucket([]byte(projectBucket)) == nil || !validSlug(id) {
		return Project{}, ErrNotFound
	}
	return load[Project](tx, projectBucket, key(k, id))
}
func activeProject(p Project) bool {
	return p.Run != nil && (p.Run.State == "running" || p.Run.State == "unknown")
}
func validateGraph(p ProjectSpec, t Team) error {
	if !validSlug(p.ID) || len(p.Nodes) > 32 || strings.TrimSpace(p.Name) == "" || len(p.Name) > 180 || len(p.Knowledge) > 6000 || p.Every < 0 || p.Every > 525600 {
		return ErrInvalid
	}
	if p.Next != "" {
		if _, err := time.Parse(time.RFC3339, p.Next); err != nil || len(p.Nodes) == 0 {
			return ErrInvalid
		}
	}
	graph := map[string][]string{}
	for _, n := range p.Nodes {
		if _, exists := graph[n.ID]; exists || !validSlug(n.ID) || strings.TrimSpace(n.Task) == "" || len(n.Task) > 6000 || n.X < 0 || n.Y < 0 || n.X > 8000 || n.Y > 8000 || len(n.After) > 32 || len(n.References) > 7 || !slices.ContainsFunc(t.Members, func(m Employee) bool { return m.ID == n.Employee }) {
			return ErrInvalid
		}
		graph[n.ID] = n.After
	}
	done, visiting := map[string]bool{}, map[string]bool{}
	var visit func(string) bool
	visit = func(id string) bool {
		if done[id] {
			return true
		}
		deps, ok := graph[id]
		if !ok || visiting[id] {
			return false
		}
		visiting[id] = true
		seen := map[string]bool{}
		for _, dep := range deps {
			if seen[dep] || !visit(dep) {
				return false
			}
			seen[dep] = true
		}
		done[id] = true
		return true
	}
	for id := range graph {
		if !visit(id) {
			return fmt.Errorf("%w: bước phụ thuộc bị trùng, thiếu hoặc có vòng lặp", ErrInvalid)
		}
	}
	return nil
}
func (s *Store) saveProject(k string, p ProjectSpec) (Project, error) {
	var out Project
	err := s.db.Update(func(tx *bolt.Tx) error {
		if _, e := projectOwner(tx, k); e != nil {
			return e
		}
		team, e := teamFor(tx, k)
		if e != nil {
			return e
		}
		if e = validateGraph(p, team); e != nil {
			return e
		}
		bucket, e := tx.CreateBucketIfNotExists([]byte(projectBucket))
		if e != nil {
			return e
		}
		old, e := projectFor(tx, k, p.ID)
		if errors.Is(e, ErrNotFound) {
			prefix := key(k, "")
			cursor := bucket.Cursor()
			count := 0
			for row, _ := cursor.Seek(prefix); bytes.HasPrefix(row, prefix); row, _ = cursor.Next() {
				count++
			}
			if count >= 50 {
				return ErrQuota
			}
		} else if e != nil {
			return e
		}
		if activeProject(old) || p.Version != old.Version {
			return ErrConflict
		}
		p.Version++
		if p.Nodes == nil {
			p.Nodes = []FlowNode{}
		}
		out = Project{ProjectSpec: p, TeamVersion: team.Version, History: old.History}
		if old.Run != nil {
			out.History = append([]ProjectRun{*old.Run}, out.History...)
		}
		out.History = out.History[:min(len(out.History), 15)]
		return save(tx, projectBucket, key(k, p.ID), out)
	})
	return out, err
}

func (s *Store) changeProject(k, pid string, version int64, action string, now time.Time) (Project, error) {
	var p Project
	err := s.db.Update(func(tx *bolt.Tx) error {
		if _, err := projectOwner(tx, k); err != nil {
			return err
		}
		var e error
		p, e = projectFor(tx, k, pid)
		if e != nil {
			return e
		}
		if p.Version != version {
			return ErrConflict
		}
		switch action {
		case "delete":
			if activeProject(p) {
				return ErrConflict
			}
			return tx.Bucket([]byte(projectBucket)).Delete(key(k, pid))
		case "stop":
			p.Next = ""
			if activeProject(p) {
				p.Run.State = "stopped"
			}
		case "start", "timer":
			if activeProject(p) || len(p.Nodes) == 0 {
				return ErrConflict
			}
			t, e := teamFor(tx, k)
			if e != nil {
				return e
			}
			stale := t.Version != p.TeamVersion
			if stale && action != "timer" {
				return fmt.Errorf("%w: hãy lưu lại dự án sau khi thay đổi đội", ErrConflict)
			}
			if !stale {
				if e = validateGraph(p.ProjectSpec, t); e != nil {
					return e
				}
			}
			if action == "timer" {
				next, err := time.Parse(time.RFC3339, p.Next)
				if err != nil || now.Before(next) {
					return ErrConflict
				}
				p.Next = ""
				if p.Every > 0 {
					delta := time.Duration(p.Every) * time.Minute
					p.Next = now.Add(delta - now.Sub(next)%delta).UTC().Format(time.RFC3339)
				}
			}
			if p.Run != nil {
				p.History = append([]ProjectRun{*p.Run}, p.History...)
				p.History = p.History[:min(len(p.History), 15)]
			}
			p.Run = &ProjectRun{ID: id(), Started: now.UTC().Format(time.RFC3339), State: "running", Jobs: map[string]string{}}
			if stale {
				p.Next = ""
				p.Run.State = "failed"
				p.Run.Problem = "Đội ngũ đã thay đổi. Hãy kiểm tra và lưu lại dự án trước khi đặt lịch."
			}
		default:
			return ErrInvalid
		}
		p.Version++
		return save(tx, projectBucket, key(k, pid), p)
	})
	return p, err
}

func jobText(j Job) string {
	var output struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
		Media string `json:"media_id"`
		Data  []struct {
			Media string `json:"media_id"`
		} `json:"data"`
	}
	if json.Unmarshal(j.Output, &output) != nil {
		return ""
	}
	if len(output.Choices) > 0 {
		return output.Choices[0].Message.Content
	}
	if len(output.Data) > 0 {
		return output.Data[0].Media
	}
	return output.Media
}

// A new run only starts on an explicit command or the saved schedule. An existing
// run advances by job ID, including after process restart. Unknown is a hard stop.
func (a *API) advanceProject(k string, p Project) {
	var who *Identity
	var team Team
	jobs := map[string]Job{}
	models := map[string]Model{}
	err := a.Store.db.View(func(tx *bolt.Tx) error {
		var err error
		who, err = projectOwner(tx, k)
		if err != nil {
			return err
		}
		team, err = teamFor(tx, k)
		if err != nil {
			return err
		}
		if p.TeamVersion != team.Version {
			return ErrConflict
		}
		for node, jid := range p.Run.Jobs {
			j, e := load[Job](tx, "jobs", []byte(jid))
			if e != nil || j.KeyID != k {
				return ErrNotFound
			}
			jobs[node] = j
		}
		for _, m := range team.Members {
			model, e := load[Model](tx, "models", []byte(m.Model))
			if e == nil {
				models[m.ID] = model
			}
		}
		return nil
	})
	finish := func(state, problem string) {
		if p.Run.State == state && p.Run.Problem == problem {
			return
		}
		_ = a.Store.db.Update(func(tx *bolt.Tx) error {
			current, e := projectFor(tx, k, p.ID)
			if e != nil || !activeProject(current) || current.Run.ID != p.Run.ID {
				return ErrConflict
			}
			current.Run.State = state
			current.Run.Problem = problem
			current.Version++
			if state == "failed" {
				current.Next = ""
			}
			return save(tx, projectBucket, key(k, p.ID), current)
		})
	}
	if err != nil {
		finish("failed", err.Error())
		return
	}
	complete := 0
	for _, j := range jobs {
		switch j.Status {
		case "completed":
			complete++
		case "unknown":
			finish("unknown", "")
			return
		case "running", "queued", "resuming":
		default:
			finish("failed", j.Status)
			return
		}
	}
	if complete == len(p.Nodes) {
		finish("completed", "")
		return
	}
	if p.Run.State == "unknown" {
		finish("running", "")
		return
	}
	for _, n := range p.Nodes {
		if p.Run.Jobs[n.ID] != "" {
			continue
		}
		model := models[n.Employee]
		if !model.Enabled || (model.Kind == "video" && (a.MediaEnabled == nil || !a.MediaEnabled(model, "generate"))) {
			finish("failed", ErrForbidden.Error())
			return
		}
		ready := true
		refs := slices.Clone(n.References)
		source := n.Source
		context := []string{}
		for _, dep := range n.After {
			j := jobs[dep]
			if j.Status != "completed" {
				ready = false
				break
			}
			v := jobText(j)
			if v == "" {
				finish("failed", "Thiếu đầu ra của bước trước")
				return
			}
			switch {
			case j.Kind == "image" && model.Kind != "text":
				refs = append(refs, v)
			case j.Kind == "video" && (model.UpstreamModel == "muse-http-video-edit" || model.UpstreamModel == "muse-http-video-extend"):
				if source != "" {
					finish("failed", "Chỉ chọn một video nguồn")
					return
				}
				source = v
			default:
				if len(v) > 3600 {
					v = strings.ToValidUTF8(v[:3600], "")
				}
				context = append(context, j.EmployeeID+"\n"+v)
			}
		}
		if !ready {
			continue
		}
		payload := map[string]any{"prompt": strings.Join([]string{p.Name, p.Knowledge, strings.Join(context, "\n"), n.Task}, "\n")}
		action := "generate"
		if len(refs) > 0 {
			payload["references"] = refs
			if model.Kind == "image" {
				action = "edit"
			}
		}
		if source != "" {
			if model.UpstreamModel != "muse-http-video-edit" && model.UpstreamModel != "muse-http-video-extend" {
				finish("failed", ErrInvalid.Error())
				return
			}
			payload["source_media_id"] = source
		}
		if action == "edit" && (a.MediaEnabled == nil || !a.MediaEnabled(model, action)) {
			finish("failed", ErrForbidden.Error())
			return
		}
		if e := a.Store.ValidatePluginRoute(model.ID, model.Kind, action); e != nil {
			finish("failed", e.Error())
			return
		}
		if !a.allowRequest(who) {
			return
		}
		raw, e := json.Marshal(payload)
		if e != nil {
			finish("failed", ErrInvalid.Error())
			return
		}
		_, e = a.Store.submitBound(who, model.ID, model.Kind, action, "project-"+p.Run.ID+"-"+n.ID, raw, n.Employee, func(tx *bolt.Tx, j *Job) error {
			current, err := projectFor(tx, k, p.ID)
			if err != nil || !activeProject(current) || current.Run.ID != p.Run.ID || current.Run.State != "running" || current.Run.Jobs[n.ID] != "" {
				return ErrConflict
			}
			t, err := teamFor(tx, k)
			if err != nil || t.Version != current.TeamVersion {
				return ErrConflict
			}
			current.Run.Jobs[n.ID] = j.ID
			j.Project = p.Name
			return save(tx, projectBucket, key(k, p.ID), current)
		})
		if e != nil {
			finish("failed", e.Error())
			return
		}
	}
}

func (a *API) tickProjects(now time.Time) {
	if a.Executor == nil {
		return
	}
	type pending struct {
		k string
		p Project
	}
	var due []pending
	if err := a.Store.db.View(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte(projectBucket))
		if b == nil {
			return nil
		}
		return b.ForEach(func(key, raw []byte) error {
			var p Project
			if err := json.Unmarshal(raw, &p); err != nil {
				return err
			}
			at, e := time.Parse(time.RFC3339, p.Next)
			if activeProject(p) || (e == nil && !now.Before(at)) {
				k, _, _ := strings.Cut(string(key), "\x00")
				due = append(due, pending{k, p})
			}
			return nil
		})
	}); err != nil {
		return
	}
	for _, x := range due {
		select {
		case <-a.stopCh:
			return
		default:
		}
		p := x.p
		if !activeProject(p) {
			var e error
			p, e = a.Store.changeProject(x.k, p.ID, p.Version, "timer", now)
			if e != nil || !activeProject(p) {
				continue
			}
		}
		a.advanceProject(x.k, p)
	}
}

// continueDiscussion keeps previous job receipts. Only the newly appended
// messages are submitted. A scheduled run cannot silently change its template.
func (s *Store) continueDiscussion(k, pid string, version int64, message string, members []string) (Project, error) {
	var p Project
	if strings.TrimSpace(message) == "" || len(message) > 3000 || len(members) == 0 {
		return p, ErrInvalid
	}
	err := s.db.Update(func(tx *bolt.Tx) error {
		who, e := projectOwner(tx, k)
		if e != nil {
			return e
		}
		p, e = projectFor(tx, k, pid)
		if e != nil {
			return e
		}
		if p.Version != version || p.Next != "" || p.Run == nil || p.Run.State != "completed" || len(p.Nodes) == 0 || len(p.Nodes)+len(members) > 32 {
			return ErrConflict
		}
		t, e := teamFor(tx, k)
		if e != nil {
			return e
		}
		if t.Version != p.TeamVersion {
			return ErrConflict
		}
		seen := map[string]bool{}
		var previous []string
		for _, n := range p.Nodes {
			j, e := load[Job](tx, "jobs", []byte(p.Run.Jobs[n.ID]))
			if e != nil || j.KeyID != k || j.Status != "completed" || j.Kind != "text" || j.ArchiveExpired {
				return ErrInvalid
			}
			previous = append(previous, n.ID)
		}
		for _, member := range members {
			idx := slices.IndexFunc(t.Members, func(m Employee) bool { return m.ID == member })
			if idx < 0 || seen[member] {
				return ErrInvalid
			}
			seen[member] = true
			model, e := load[Model](tx, "models", []byte(t.Members[idx].Model))
			if e != nil || model.Kind != "text" || !model.Enabled || !keyCanUse(tx, who.Key, model.ID) {
				return ErrForbidden
			}
			i := len(p.Nodes)
			n := FlowNode{ID: "step-" + id(), Employee: member, Task: message, X: 20 + i%3*318, Y: 20 + i/3*300, After: slices.Clone(previous[max(0, len(previous)-3):])}
			p.Nodes = append(p.Nodes, n)
			previous = append(previous, n.ID)
		}
		p.Run.State = "running"
		p.Version++
		return save(tx, projectBucket, key(k, pid), p)
	})
	return p, err
}
