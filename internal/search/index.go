package search

import (
	"cmp"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

type Change struct {
	EntryID    string `json:"entryId"`
	PageID     string `json:"pageId"`
	Generation int64  `json:"generation"`
}

type record struct {
	Hash       string `json:"hash"`
	Generation int64  `json:"generation"`
	Lang       string `json:"lang,omitempty"`
	Stale      bool   `json:"stale,omitempty"`
}

// The manifest is the commit point. Keep its high-water mark even when the
// last page is removed, and never expose partially written page data.
type manifest struct {
	Root       string            `json:"root"`
	Generation int64             `json:"generation"`
	Pages      map[string]record `json:"pages"`
	Failed     map[string]string `json:"failed,omitempty"`
}

func load(dir string) (*manifest, error) {
	m := &manifest{Pages: make(map[string]record)}
	data, err := os.ReadFile(filepath.Join(dir, "index.json"))
	if errors.Is(err, os.ErrNotExist) {
		return m, nil
	}
	if err != nil {
		return nil, err
	}
	if err = json.Unmarshal(data, m); err != nil || m.Pages == nil {
		return nil, errors.New("invalid search manifest")
	}
	return m, nil
}

func writeJSON(dir, name string, value any) error {
	f, err := os.CreateTemp(dir, ".pending-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(value)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), filepath.Join(dir, name))
}

func pageFile(generation int64) string {
	return strconv.FormatInt(generation, 10) + ".json"
}

// Never deliver the prior root while a changed notebook is being reconciled.
func (idx *Index) current(uid string) (*manifest, error) {
	m, err := load(idx.fs.SearchDir(uid))
	if err != nil {
		return nil, err
	}
	root, _, err := idx.fs.BlobStorage(uid).GetRootIndex()
	if err != nil || root != m.Root {
		return nil, errors.New("search index not ready")
	}
	return m, nil
}

func (idx *Index) Delta(uid string, since int64) (int64, []Change, error) {
	m, err := idx.current(uid)
	if err != nil {
		return 0, nil, err
	}
	changed := []Change{}
	for key, rec := range m.Pages {
		if !rec.Stale && rec.Generation > since {
			doc, page, _ := strings.Cut(key, "/")
			changed = append(changed, Change{doc, page, rec.Generation})
		}
	}
	slices.SortFunc(changed, func(a, b Change) int { return cmp.Compare(a.Generation, b.Generation) })
	return m.Generation, changed, nil
}

func (idx *Index) Page(uid, doc, page string) ([]byte, int64, error) {
	m, err := idx.current(uid)
	if err != nil {
		return nil, 0, err
	}
	rec, ok := m.Pages[doc+"/"+page]
	if !ok || rec.Stale {
		return nil, 0, os.ErrNotExist
	}
	data, err := os.ReadFile(filepath.Join(idx.fs.SearchDir(uid), pageFile(rec.Generation)))
	return data, rec.Generation, err
}
