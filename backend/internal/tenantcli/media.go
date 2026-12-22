package tenantcli

import (
	"bytes"
	stdjson "encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/MoeForge/moego/json"
	bolt "go.etcd.io/bbolt"
)

const MediaStorageLimit int64 = 5_000_000_000
const MaxMediaFileSize int64 = 100_000_000
const MaxMediaReferenceBytes int64 = 20_000_000

type Media struct {
	ID        string `json:"id"`
	UserID    string `json:"user_id"`
	KeyID     string `json:"key_id"`
	JobID     string `json:"job_id,omitempty"`
	MIME      string `json:"mime"`
	Size      int64  `json:"size"`
	CreatedAt string `json:"created_at"`
}

func mediaMIME(sniff []byte) string {
	switch {
	case len(sniff) >= 8 && string(sniff[:8]) == "\x89PNG\r\n\x1a\n":
		return "image/png"
	case len(sniff) >= 3 && string(sniff[:3]) == "\xff\xd8\xff":
		return "image/jpeg"
	case len(sniff) >= 12 && string(sniff[:4]) == "RIFF" && string(sniff[8:12]) == "WEBP":
		return "image/webp"
	case len(sniff) >= 12 && string(sniff[:4]) == "RIFF" && string(sniff[8:12]) == "WAVE":
		return "audio/wav"
	case len(sniff) >= 3 && string(sniff[:3]) == "ID3":
		return "audio/mpeg"
	case len(sniff) >= 2 && sniff[0] == 0xff && sniff[1]&0xe0 == 0xe0:
		return "audio/mpeg"
	case len(sniff) >= 4 && string(sniff[:4]) == "fLaC":
		return "audio/flac"
	case len(sniff) >= 4 && string(sniff[:4]) == "OggS":
		return "audio/ogg"
	case len(sniff) >= 12 && string(sniff[4:8]) == "ftyp":
		return "video/mp4"
	default:
		return ""
	}
}

func (s *Store) mediaDir() string { return filepath.Join(filepath.Dir(s.path), "media") }

func (s *Store) PutMedia(userID, keyID, jobID string, body io.Reader, maxSize int64) (Media, error) {
	return s.putMedia(userID, keyID, jobID, body, maxSize, false)
}
func (s *Store) putMedia(userID, keyID, jobID string, body io.Reader, maxSize int64, videoSource bool) (Media, error) {
	return s.storeMedia(userID, keyID, jobID, body, maxSize, videoSource, "")
}
func (s *Store) storeMedia(userID, keyID, jobID string, body io.Reader, maxSize int64, videoSource bool, document string) (Media, error) {
	s.mediaMu.Lock()
	defer s.mediaMu.Unlock()
	if userID == "" || keyID == "" || body == nil || maxSize <= 0 || maxSize > MaxMediaFileSize {
		return Media{}, ErrInvalid
	}
	if err := os.MkdirAll(s.mediaDir(), 0700); err != nil {
		return Media{}, err
	}
	tmp, err := os.CreateTemp(s.mediaDir(), ".upload-*")
	if err != nil {
		return Media{}, err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	n, err := io.Copy(tmp, io.LimitReader(body, maxSize+1))
	if err != nil {
		return Media{}, err
	}
	if n == 0 || n > maxSize {
		return Media{}, ErrInvalid
	}
	if _, err = tmp.Seek(0, io.SeekStart); err != nil {
		return Media{}, err
	}
	sniff := make([]byte, 512)
	count, err := tmp.Read(sniff)
	if err != nil && !errors.Is(err, io.EOF) {
		return Media{}, err
	}
	mime := mediaMIME(sniff[:count])
	if document != "" {
		mime = document
	} else if mime == "" || jobID == "" && !strings.HasPrefix(mime, "image/") && !(videoSource && mime == "video/mp4") {
		return Media{}, ErrInvalid
	}
	if err := tmp.Sync(); err != nil {
		return Media{}, err
	}
	if err := tmp.Close(); err != nil {
		return Media{}, err
	}
	item := Media{ID: id(), UserID: userID, KeyID: keyID, JobID: jobID, MIME: mime, Size: n, CreatedAt: timestamp()}
	path := filepath.Join(s.mediaDir(), item.ID)
	if err := os.Rename(tmp.Name(), path); err != nil {
		return Media{}, err
	}
	if err := s.db.Update(func(tx *bolt.Tx) error { return save(tx, "files", []byte(item.ID), item) }); err != nil {
		_ = os.Remove(path)
		return Media{}, err
	}
	if err := s.pruneMedia(time.Now(), MediaStorageLimit); err != nil {
		_ = s.db.Update(func(tx *bolt.Tx) error { return tx.Bucket([]byte("files")).Delete([]byte(item.ID)) })
		_ = os.Remove(path)
		return Media{}, err
	}
	return item, nil
}

func (s *Store) GetMedia(userID, keyID, mediaID string) (Media, *os.File, error) {
	if len(mediaID) != 32 || strings.Trim(mediaID, "0123456789abcdef") != "" {
		return Media{}, nil, ErrNotFound
	}
	var item Media
	if err := s.db.View(func(tx *bolt.Tx) error {
		var err error
		item, err = load[Media](tx, "files", []byte(mediaID))
		return err
	}); err != nil || item.UserID != userID || item.KeyID != keyID {
		return Media{}, nil, ErrNotFound
	}
	f, err := os.Open(filepath.Join(s.mediaDir(), mediaID))
	if err != nil {
		return Media{}, nil, ErrNotFound
	}
	return item, f, nil
}

// PruneMedia removes the oldest completed media first. Metadata is deleted in
// the same database transaction as the selection, then the unlinked files are
// removed. Missing files are harmless after a process interruption.
func (s *Store) PruneMedia(now time.Time, limit int64) error {
	s.mediaMu.Lock()
	defer s.mediaMu.Unlock()
	return s.pruneMedia(now, limit)
}

func (s *Store) pruneMedia(now time.Time, limit int64) error {
	if limit < 0 {
		return ErrInvalid
	}
	var removed []string
	err := s.db.Update(func(tx *bolt.Tx) error {
		bucket := tx.Bucket([]byte("files"))
		var items []Media
		var total int64
		activeRefs := make(map[string]bool)
		if err := tx.Bucket([]byte("jobs")).ForEach(func(_, raw []byte) error {
			var job Job
			if err := json.Unmarshal(raw, &job); err != nil {
				return err
			}
			if taskCanExpire(job) || job.ArchiveExpired {
				return nil
			}
			var input struct {
				Source     json.RawMessage `json:"source_media_id"`
				References []string        `json:"references"`
			}
			if len(job.Input) > 0 && json.Unmarshal(job.Input, &input) != nil {
				return ErrInvalid
			}
			var source string
			if job.Snapshot.Provider == MuseProvider && json.Unmarshal(input.Source, &source) == nil && source != "" {
				activeRefs[source] = true
			}
			for _, id := range input.References {
				activeRefs[id] = true
			}
			return nil
		}); err != nil {
			return err
		}
		if err := bucket.ForEach(func(_, raw []byte) error {
			var item Media
			if err := json.Unmarshal(raw, &item); err != nil {
				return err
			}
			items = append(items, item)
			total += item.Size
			return nil
		}); err != nil {
			return err
		}
		sort.Slice(items, func(i, j int) bool {
			if items[i].CreatedAt == items[j].CreatedAt {
				return items[i].ID < items[j].ID
			}
			return items[i].CreatedAt < items[j].CreatedAt
		})
		for _, item := range items {
			if activeRefs[item.ID] {
				continue
			}
			created, _ := time.Parse(time.RFC3339Nano, item.CreatedAt)
			if total <= limit && created.After(now.Add(-TaskRetention)) {
				continue
			}
			if item.JobID != "" {
				job, err := load[Job](tx, "jobs", []byte(item.JobID))
				if err == nil && !taskCanExpire(job) {
					continue
				}
			}
			if err := bucket.Delete([]byte(item.ID)); err != nil {
				return err
			}
			removed = append(removed, item.ID)
			total -= item.Size
		}
		if total > limit {
			return ErrStorageCapacity
		}
		return nil
	})
	if err != nil {
		return err
	}
	for _, mediaID := range removed {
		if err := os.Remove(filepath.Join(s.mediaDir(), mediaID)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	entries, err := os.ReadDir(s.mediaDir())
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() {
			continue
		}
		if strings.HasPrefix(name, ".upload-") {
			info, err := entry.Info()
			if err == nil && info.ModTime().Before(now.Add(-24*time.Hour)) {
				_ = os.Remove(filepath.Join(s.mediaDir(), name))
			}
			continue
		}
		if len(name) != 32 || strings.Trim(name, "0123456789abcdef") != "" {
			continue
		}
		present := false
		if err := s.db.View(func(tx *bolt.Tx) error { present = tx.Bucket([]byte("files")).Get([]byte(name)) != nil; return nil }); err != nil {
			return err
		}
		if !present {
			_ = os.Remove(filepath.Join(s.mediaDir(), name))
		}
	}
	return nil
}

var documentTypes = map[string]string{
	".pdf": "application/pdf", ".csv": "text/csv", ".json": "application/json", ".md": "text/markdown", ".txt": "text/plain",
}

func chatDocument(mime string) bool {
	for _, v := range documentTypes {
		if v == mime {
			return true
		}
	}
	return false
}

// Only explicitly requested document uploads enter this path. Store opaque
// media IDs, never use the supplied file name as a local path.
func (s *Store) PutDocument(user, key, job, name string, body io.Reader) (Media, error) {
	ext := strings.ToLower(filepath.Ext(name))
	mime := documentTypes[ext]
	if mime == "" {
		return Media{}, ErrInvalid
	}
	b, err := io.ReadAll(io.LimitReader(body, (2<<20)+1))
	if err != nil || len(b) == 0 || len(b) > 2<<20 {
		return Media{}, ErrInvalid
	}
	if ext == ".pdf" {
		if !bytes.HasPrefix(b, []byte("%PDF-")) || !bytes.Contains(b, []byte("%%EOF")) {
			return Media{}, ErrInvalid
		}
	} else if !utf8.Valid(b) || bytes.IndexByte(b, 0) >= 0 || ext == ".json" && !stdjson.Valid(b) {
		return Media{}, ErrInvalid
	}
	return s.storeMedia(user, key, job, bytes.NewReader(b), 2<<20, false, mime)
}
