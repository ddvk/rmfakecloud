package search

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/ddvk/rmfakecloud/internal/common"
	"github.com/ddvk/rmfakecloud/internal/hwr"
	"github.com/ddvk/rmfakecloud/internal/model"
	"github.com/ddvk/rmfakecloud/internal/storage"
	"github.com/ddvk/rmfakecloud/internal/storage/fs"
	"github.com/ddvk/rmfakecloud/internal/storage/models"
	"github.com/google/uuid"
	log "github.com/sirupsen/logrus"
)

// Index has one writer. A user can have at most one outstanding rescan,
// including when another root arrives during a recognition request.
type Index struct {
	fs     *fs.FileSystemStorage
	client *hwr.HWRClient
	ctx    context.Context
	cancel context.CancelFunc

	mu      sync.Mutex
	pending map[string]bool
	wake    chan struct{}
	done    chan struct{}
}

func New(store *fs.FileSystemStorage, client *hwr.HWRClient) *Index {
	ctx, cancel := context.WithCancel(context.Background())
	idx := &Index{
		fs: store, client: client, ctx: ctx, cancel: cancel,
		pending: make(map[string]bool), wake: make(chan struct{}, 1), done: make(chan struct{}),
	}
	go idx.run()
	return idx
}

func (idx *Index) Stop() {
	idx.cancel()
	<-idx.done
}

func (idx *Index) Available(user *model.User) bool {
	return user.Sync15 && idx.client.Configured()
}

// Host omits any credentials and URL parameters from the web setting.
func (idx *Index) Host() string {
	u, err := url.Parse(idx.client.Host())
	if err != nil {
		return ""
	}
	return u.Host
}

func (idx *Index) Enabled(uid string) bool {
	user, err := idx.fs.GetUser(uid)
	return err == nil && user.HandwritingSearch && idx.Available(user)
}

func (idx *Index) Schedule(uid string) {
	if !idx.client.Configured() {
		return
	}
	idx.mu.Lock()
	idx.pending[uid] = true
	idx.mu.Unlock()
	select {
	case idx.wake <- struct{}{}:
	default:
	}
}

func (idx *Index) run() {
	defer close(idx.done)
	for {
		select {
		case <-idx.ctx.Done():
			return
		case <-idx.wake:
			idx.mu.Lock()
			pending := idx.pending
			idx.pending = make(map[string]bool)
			idx.mu.Unlock()
			for uid := range pending {
				if idx.ctx.Err() == nil && idx.Enabled(uid) {
					if err := idx.scan(uid); err != nil {
						// Neither provider responses nor notebook contents belong in logs.
						log.Warn("Handwriting search: could not update index")
					}
				}
			}
		}
	}
}

func (idx *Index) scan(uid string) error {
	tree, err := idx.fs.GetCachedTree(uid)
	if err != nil || tree.Hash == "" {
		return err
	}
	blobs := idx.fs.BlobStorage(uid)
	current := func() bool {
		root, _, err := blobs.GetRootIndex()
		return err == nil && root == tree.Hash && idx.ctx.Err() == nil && idx.Enabled(uid)
	}
	pages, err := notebookPages(tree, blobs)
	if err != nil || !current() {
		return err
	}
	dir := idx.fs.SearchDir(uid)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	m, err := load(dir)
	if err != nil {
		return err
	}
	// Hide changed pages before remote I/O. Keep the old record until a
	// replacement is ready: a missing blob isn't evidence of deletion.
	var obsolete []string
	for key, rec := range m.Pages {
		name := pageFile(rec.Generation)
		if hash, exists := pages[key]; exists {
			rec.Stale = hash != rec.Hash
			m.Pages[key] = rec
			if _, err := os.Stat(filepath.Join(dir, name)); err == nil {
				continue
			} else if !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
		obsolete = append(obsolete, name)
		delete(m.Pages, key)
	}
	if tree.Hash != m.Root || len(obsolete) != 0 {
		m.Root = tree.Hash
		if err := writeJSON(dir, "index.json", m); err != nil {
			return err
		}
		for _, name := range obsolete {
			os.Remove(filepath.Join(dir, name))
		}
	}

	for key, hash := range pages {
		old, exists := m.Pages[key]
		if exists && !old.Stale {
			continue
		}
		page, ink, err := readPage(blobs, hash)
		if err != nil {
			log.Warn("Handwriting search: could not read notebook page")
			continue
		}
		if !current() {
			return nil
		}
		if err := recognize(idx.ctx, idx.client, page, ink); err != nil {
			log.Warn("Handwriting search: could not map recognized ink")
			continue
		}
		if !current() {
			return nil
		}
		m.Generation++
		if err := writeJSON(dir, pageFile(m.Generation), page); err != nil {
			return err
		}
		m.Pages[key] = record{Hash: hash, Generation: m.Generation}
		if err := writeJSON(dir, "index.json", m); err != nil {
			return err
		}
		if exists {
			os.Remove(filepath.Join(dir, pageFile(old.Generation)))
		}
	}
	return nil
}

func readPage(blobs models.RemoteStorage, hash string) (*Page, []stroke, error) {
	r, err := blobs.GetReader(hash)
	if err != nil {
		return nil, nil, err
	}
	defer r.Close()
	const maxPage = 32 << 20
	data, err := io.ReadAll(io.LimitReader(r, maxPage+1))
	if err != nil || len(data) > maxPage || fmt.Sprintf("%x", sha256.Sum256(data)) != hash {
		return nil, nil, errors.New("invalid page blob")
	}
	return readInk(bytes.NewReader(data))
}

func notebookPages(tree *models.HashTree, blobs models.RemoteStorage) (map[string]string, error) {
	pages := make(map[string]string)
	for _, doc := range tree.Docs {
		if doc.Deleted || doc.Parent == "trash" || doc.CollectionType != common.DocumentType ||
			doc.PayloadType != "notebook" || !validID(doc.EntryName) {
			continue
		}
		var active map[string]bool
		for _, file := range doc.Files {
			if file.IsContent() {
				var err error
				active, err = activePages(blobs, file.Hash)
				if err != nil {
					return nil, err
				}
				break
			}
		}
		for _, file := range doc.Files {
			prefix, name, ok := strings.Cut(file.EntryName, "/")
			id, rm := strings.CutSuffix(name, storage.RmFileExt)
			if ok && rm && prefix == doc.EntryName && validID(id) && (active == nil || active[id]) {
				pages[prefix+"/"+id] = file.Hash
			}
		}
	}
	return pages, nil
}

func validID(id string) bool {
	return len(id) == 36 && uuid.Validate(id) == nil
}

// A notebook may still contain the .rm blob of a removed page.
func activePages(blobs models.RemoteStorage, hash string) (map[string]bool, error) {
	r, err := blobs.GetReader(hash)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	var content struct {
		Pages  []string `json:"pages"`
		CPages struct {
			Pages []struct {
				ID      string `json:"id"`
				Deleted *struct {
					Value any `json:"value"`
				} `json:"deleted"`
			} `json:"pages"`
		} `json:"cPages"`
	}
	if err := json.NewDecoder(r).Decode(&content); err != nil {
		return nil, err
	}
	if content.CPages.Pages == nil && content.Pages == nil {
		return nil, nil
	}
	active := make(map[string]bool)
	if content.CPages.Pages != nil {
		for _, p := range content.CPages.Pages {
			active[p.ID] = p.Deleted == nil || p.Deleted.Value == false || p.Deleted.Value == float64(0)
		}
	} else {
		for _, id := range content.Pages {
			active[id] = true
		}
	}
	return active, nil
}
