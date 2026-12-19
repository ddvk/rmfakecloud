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
	"slices"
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

func (idx *Index) DefaultLang() string {
	if lang := idx.client.LangOverride(); lang != "" {
		return lang
	}
	return "en_US"
}

func (idx *Index) lang(uid string) string {
	if user, err := idx.fs.GetUser(uid); err == nil && user.HandwritingSearchLang != "" {
		return user.HandwritingSearchLang
	}
	return idx.DefaultLang()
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

func (idx *Index) drain() map[string]bool {
	idx.mu.Lock()
	defer idx.mu.Unlock()
	pending := idx.pending
	idx.pending = make(map[string]bool)
	return pending
}

func (idx *Index) run() {
	defer close(idx.done)
	var queue []*job
	var flying *work
	results := make(chan work, 1)
	for {
		for flying == nil && len(queue) > 0 && idx.ctx.Err() == nil {
			var err error
			if flying, err = idx.start(queue[0], results); err != nil {
				log.Warn("Handwriting search: could not update index")
			}
			if flying == nil {
				queue = queue[1:]
			}
		}
		select {
		case <-idx.ctx.Done():
			if flying != nil {
				// The page in flight may still write its marker: Stop waits for it.
				<-results
			}
			return
		case <-idx.wake:
			queue = idx.refresh(queue, flying)
		case w := <-results:
			flying = nil
			// A sync that landed during the flight must not cost this result.
			queue = idx.finish(idx.refresh(queue, nil), w)
		}
	}
}

func (idx *Index) refresh(queue []*job, flying *work) []*job {
	for uid := range idx.drain() {
		if idx.ctx.Err() != nil {
			break
		}
		queue = slices.DeleteFunc(queue, func(j *job) bool { return j.uid == uid })
		if !idx.Enabled(uid) {
			continue
		}
		j, err := idx.reconcile(uid, flying != nil && flying.uid == uid)
		if err != nil {
			// Neither provider responses nor notebook contents belong in logs.
			log.Warn("Handwriting search: could not update index")
		} else if j != nil && len(j.todo) > 0 {
			// A new job has not had its turn in this round yet.
			queue = slices.Insert(queue, 0, j)
		}
	}
	return queue
}

// A reconcile may have replaced the job: only the current one takes the result.
func (idx *Index) finish(queue []*job, w work) []*job {
	i := slices.IndexFunc(queue, func(j *job) bool { return j.uid == w.uid })
	if i < 0 {
		return queue
	}
	j := queue[i]
	at := slices.Index(j.todo, w.key)
	if at < 0 || j.lang != w.lang || j.pages[w.key] != w.hash {
		return queue
	}
	queue = slices.Delete(queue, i, i+1)
	j.todo = slices.Delete(j.todo, at, at+1)
	if more, err := idx.commit(j, w); err != nil {
		log.Warn("Handwriting search: could not update index")
	} else if more && len(j.todo) > 0 {
		queue = append(queue, j)
	}
	return queue
}

type job struct {
	uid, root, lang, dir string
	blobs                models.RemoteStorage
	m                    *manifest
	pages                map[string]string
	todo                 []string
}

type work struct {
	uid, key, hash, lang string
	page                 *Page
	err                  error
}

func (idx *Index) valid(j *job) bool {
	root, _, err := j.blobs.GetRootIndex()
	return err == nil && root == j.root && idx.ctx.Err() == nil && idx.Enabled(j.uid) && idx.lang(j.uid) == j.lang
}

var errPanic = errors.New("recovered panic")

// Blobs and provider responses are untrusted: a panic must not take the server down.
func recovered(err *error) {
	if recover() != nil {
		*err = errPanic
	}
}

// Identifies a failed page in the manifest: the same ink and language fail again.
func attempt(hash, lang string) string {
	return hash + ":" + lang
}

// Unreadable ink fails in every language, so that record is the bare hash.
func (m *manifest) failed(key, hash, lang string) bool {
	failed, exists := m.Failed[key]
	return exists && (failed == hash || failed == attempt(hash, lang))
}

// No network I/O here: every user's root advances before anyone's backlog.
func (idx *Index) reconcile(uid string, flying bool) (j *job, err error) {
	defer recovered(&err)
	tree, err := idx.fs.GetCachedTree(uid)
	if err != nil || tree.Hash == "" {
		return nil, err
	}
	j = &job{uid: uid, root: tree.Hash, lang: idx.lang(uid), dir: idx.fs.SearchDir(uid), blobs: idx.fs.BlobStorage(uid)}
	pages, unknown := notebookPages(tree, j.blobs)
	if !idx.valid(j) {
		return nil, nil
	}
	if err := os.MkdirAll(j.dir, 0700); err != nil {
		return nil, err
	}
	m, err := load(j.dir)
	if err != nil {
		return nil, err
	}
	j.m, j.pages = m, pages
	changed := m.Root != j.root
	m.Root = j.root
	if m.Failed == nil {
		m.Failed = make(map[string]string)
	}
	// A leftover marker means the parser killed the previous process.
	marker := filepath.Join(j.dir, parsingFile)
	if data, err := os.ReadFile(marker); err == nil && !flying {
		if key, failed, ok := strings.Cut(string(data), " "); ok {
			m.Failed[key] = failed
			changed = true
		}
	}
	// Hide changed pages before remote I/O. Keep the old record until a
	// replacement is ready: a missing blob isn't evidence of deletion.
	var obsolete []string
	for key, rec := range m.Pages {
		name := pageFile(rec.Generation)
		doc, _, _ := strings.Cut(key, "/")
		if hash, exists := pages[key]; exists || unknown[doc] {
			if rec.Lang == "" {
				// Records older than the language setting used the default.
				rec.Lang = idx.DefaultLang()
				changed = true
			}
			stale := hash != rec.Hash || rec.Lang != j.lang
			changed = changed || stale != rec.Stale
			rec.Stale = stale
			m.Pages[key] = rec
			if _, err := os.Stat(filepath.Join(j.dir, name)); err == nil {
				continue
			} else if !errors.Is(err, os.ErrNotExist) {
				return nil, err
			}
		}
		obsolete = append(obsolete, name)
		delete(m.Pages, key)
		changed = true
	}
	for key := range m.Failed {
		doc, _, _ := strings.Cut(key, "/")
		if hash, exists := pages[key]; !unknown[doc] && (!exists || !m.failed(key, hash, j.lang)) {
			delete(m.Failed, key)
			changed = true
		}
	}
	if changed {
		if err := writeJSON(j.dir, "index.json", m); err != nil {
			return nil, err
		}
		for _, name := range obsolete {
			os.Remove(filepath.Join(j.dir, name))
		}
	}
	if !flying {
		os.Remove(marker)
	}
	for key, hash := range pages {
		if rec, exists := m.Pages[key]; (!exists || rec.Stale) && !m.failed(key, hash, j.lang) {
			j.todo = append(j.todo, key)
		}
	}
	return j, nil
}

func (idx *Index) start(j *job, results chan<- work) (w *work, err error) {
	defer recovered(&err)
	if !idx.valid(j) {
		return nil, nil
	}
	key := j.todo[0]
	w = &work{uid: j.uid, key: key, hash: j.pages[key], lang: j.lang}
	go idx.fetch(*w, j.blobs, j.dir, results)
	return w, nil
}

var (
	errBlob    = errors.New("unreadable page blob")
	errAborted = errors.New("page not attempted")
)

// Runs off the owner goroutine and always sends exactly one result.
func (idx *Index) fetch(w work, blobs models.RemoteStorage, dir string, results chan<- work) {
	defer func() {
		if recover() != nil {
			w.err = errAborted
		}
		results <- w
	}()
	data, err := readBlob(blobs, w.hash)
	if err != nil {
		w.err = errBlob
		return
	}
	marker := filepath.Join(dir, parsingFile)
	if err := os.WriteFile(marker, []byte(w.key+" "+w.hash), 0600); err != nil {
		w.err = errAborted
		return
	}
	w.page, w.err = idx.text(w.lang, marker, data)
}

func (idx *Index) commit(j *job, w work) (more bool, err error) {
	defer recovered(&err)
	switch {
	case !idx.valid(j):
		return false, nil
	case errors.Is(w.err, errBlob):
		// Possibly mid-upload: neither a failed attempt nor a reason to stop.
		log.Warn("Handwriting search: could not read notebook page")
		return true, nil
	case errors.Is(w.err, errAborted):
		return false, w.err
	case errors.Is(w.err, errProvider):
		// An outage or exhausted quota costs one request per user per sync.
		log.Warn("Handwriting search: recognition request failed")
		return false, nil
	case w.err != nil:
		log.Warn("Handwriting search: could not recognize notebook page")
		j.m.Failed[w.key] = attempt(w.hash, j.lang)
		if errors.Is(w.err, errInk) {
			j.m.Failed[w.key] = w.hash
		}
		return true, writeJSON(j.dir, "index.json", j.m)
	}
	old, exists := j.m.Pages[w.key]
	j.m.Generation++
	if err := writeJSON(j.dir, pageFile(j.m.Generation), w.page); err != nil {
		return false, err
	}
	j.m.Pages[w.key] = record{Hash: w.hash, Generation: j.m.Generation, Lang: j.lang}
	if err := writeJSON(j.dir, "index.json", j.m); err != nil {
		return false, err
	}
	if exists {
		os.Remove(filepath.Join(j.dir, pageFile(old.Generation)))
	}
	return true, nil
}

func readBlob(blobs models.RemoteStorage, hash string) ([]byte, error) {
	r, err := blobs.GetReader(hash)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	const maxPage = 32 << 20
	data, err := io.ReadAll(io.LimitReader(r, maxPage+1))
	if err != nil || len(data) > maxPage || fmt.Sprintf("%x", sha256.Sum256(data)) != hash {
		return nil, errors.New("invalid page blob")
	}
	return data, nil
}

func (idx *Index) text(lang, marker string, data []byte) (page *Page, err error) {
	defer recovered(&err)
	page, ink, err := parse(marker, data)
	if err != nil {
		return nil, errors.Join(errInk, err)
	}
	return page, recognize(idx.ctx, idx.client, lang, page, ink)
}

const parsingFile = "parsing"

var errInk = errors.New("unreadable ink")

// The parser can exhaust memory (ghchinoy/go-rmscene#2); only the marker outlives that.
func parse(marker string, data []byte) (page *Page, ink []stroke, err error) {
	defer recovered(&err)
	defer os.Remove(marker)
	return readInk(bytes.NewReader(data))
}

// Unknown notebooks cannot be listed yet, which says nothing about their pages.
func notebookPages(tree *models.HashTree, blobs models.RemoteStorage) (pages map[string]string, unknown map[string]bool) {
	pages = make(map[string]string)
	unknown = make(map[string]bool)
	for _, doc := range tree.Docs {
		// Stale or undecodable files and type say nothing about a notebook's pages.
		if doc.Incomplete || doc.CollectionType == "" || doc.CollectionType == common.DocumentType && doc.PayloadType == "" {
			unknown[doc.EntryName] = true
			continue
		}
		if doc.Deleted || doc.Parent == "trash" || doc.CollectionType != common.DocumentType ||
			doc.PayloadType != "notebook" || !validID(doc.EntryName) {
			continue
		}
		var active map[string]bool
		var err error
		for _, file := range doc.Files {
			if file.IsContent() {
				active, err = activePages(blobs, file.Hash)
				break
			}
		}
		if err != nil {
			unknown[doc.EntryName] = true
			continue
		}
		for _, file := range doc.Files {
			prefix, name, ok := strings.Cut(file.EntryName, "/")
			id, rm := strings.CutSuffix(name, storage.RmFileExt)
			if ok && rm && prefix == doc.EntryName && validID(id) && (active == nil || active[id]) {
				pages[prefix+"/"+id] = file.Hash
			}
		}
	}
	return pages, unknown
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
