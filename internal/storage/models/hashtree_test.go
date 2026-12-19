package models

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"os"
	"path/filepath"
	"testing"

	"github.com/ddvk/rmfakecloud/internal/common"
	"github.com/stretchr/testify/require"
)

type fakeStorage struct {
	root  string
	gen   int64
	blobs map[string][]byte
}

func newFakeStorage() *fakeStorage {
	return &fakeStorage{blobs: map[string][]byte{}}
}

func (f *fakeStorage) GetRootIndex() (string, int64, error) {
	return f.root, f.gen, nil
}

func (f *fakeStorage) GetReader(hash string) (io.ReadCloser, error) {
	data, ok := f.blobs[hash]
	if !ok {
		return nil, errors.New("blob not found: " + hash)
	}
	return io.NopCloser(bytes.NewReader(data)), nil
}

func readIndex(t *testing.T, r io.ReadCloser, err error) []byte {
	t.Helper()
	require.NoError(t, err)
	defer r.Close()
	data, err := io.ReadAll(r)
	require.NoError(t, err)
	return data
}

func docIndex(t *testing.T, doc *HashDoc) []byte {
	t.Helper()
	r, err := doc.IndexReader()
	return readIndex(t, r, err)
}

func (f *fakeStorage) doc(t *testing.T, id string, files map[string]string) *HashDoc {
	t.Helper()
	doc := NewHashDoc("", id, common.DocumentType)
	for suffix, data := range files {
		hash, size, err := Hash(bytes.NewReader([]byte(data)))
		require.NoError(t, err)
		f.blobs[hash] = []byte(data)
		require.NoError(t, doc.AddFile(NewHashEntry(hash, id+suffix, size)))
	}
	f.blobs[doc.Hash] = docIndex(t, doc)
	return doc
}

func (f *fakeStorage) publishTree(t *testing.T, tree *HashTree) {
	t.Helper()
	r, err := tree.RootIndex()
	f.blobs[tree.Hash] = readIndex(t, r, err)
	f.root = tree.Hash
	f.gen++
}

func (f *fakeStorage) publish(t *testing.T, docs ...*HashDoc) {
	t.Helper()
	tree := &HashTree{SchemaVersion: schemaVersionV3}
	for _, doc := range docs {
		require.NoError(t, tree.Add(doc))
	}
	f.publishTree(t, tree)
}

func notebook(name string) map[string]string {
	return map[string]string{
		".metadata": `{"visibleName":"` + name + `","type":"DocumentType"}`,
		".content":  `{"fileType":"notebook","fontName":"` + name + `"}`,
		"/page.rm":  "ink of " + name,
	}
}

func mirror(t *testing.T, tree *HashTree, f *fakeStorage) bool {
	t.Helper()
	changed, err := tree.Mirror(f)
	require.NoError(t, err)
	return changed
}

func findDoc(t *testing.T, tree *HashTree, id string) *HashDoc {
	t.Helper()
	doc, err := tree.FindDoc(id)
	require.NoError(t, err)
	return doc
}

func fileHash(t *testing.T, doc *HashDoc, suffix string) string {
	t.Helper()
	for _, file := range doc.Files {
		if file.EntryName == doc.EntryName+suffix {
			return file.Hash
		}
	}
	t.Fatalf("%s has no %s", doc.EntryName, suffix)
	return ""
}

func TestMirrorFlagsOnlyTheBrokenDoc(t *testing.T) {
	cases := map[string]string{
		"missing index":    "",
		"missing metadata": ".metadata",
		"missing content":  ".content",
	}
	for name, suffix := range cases {
		t.Run(name, func(t *testing.T) {
			f := newFakeStorage()
			good := f.doc(t, "good", notebook("Good"))
			bad := f.doc(t, "bad", notebook("Bad"))
			f.publish(t, good, bad)
			hash := bad.Hash
			if suffix != "" {
				hash = fileHash(t, bad, suffix)
			}
			blob := f.blobs[hash]
			delete(f.blobs, hash)

			tree := &HashTree{}
			require.True(t, mirror(t, tree, f))
			require.Equal(t, f.root, tree.Hash)
			require.Len(t, tree.Docs, 2)

			doc := findDoc(t, tree, "good")
			require.False(t, doc.Incomplete)
			require.Equal(t, "Good", doc.DocumentName)
			require.Equal(t, "notebook", doc.PayloadType)
			require.Equal(t, good.Files, doc.Files)

			doc = findDoc(t, tree, "bad")
			require.True(t, doc.Incomplete)
			require.Equal(t, bad.Hash, doc.Hash)
			require.Equal(t, 3, doc.Subfiles)
			require.Equal(t, bad.Size, doc.Size)
			require.Empty(t, doc.Files)
			require.Empty(t, doc.DocumentName)

			f.blobs[hash] = blob
			require.True(t, mirror(t, tree, f))
			doc = findDoc(t, tree, "bad")
			require.False(t, doc.Incomplete)
			require.Equal(t, "Bad", doc.DocumentName)
			require.Equal(t, "notebook", doc.PayloadType)
			require.Equal(t, bad.Files, doc.Files)
		})
	}
}

func TestMirrorToleratesMalformedJSON(t *testing.T) {
	cases := map[string]struct {
		files             map[string]string
		name, payloadType string
	}{
		"invalid metadata": {map[string]string{".metadata": "{not json"}, "", "notebook"},
		"invalid content":  {map[string]string{".content": "{not json"}, "Odd", ""},
		"mistyped fields": {map[string]string{
			".metadata": `{"version":"7","visibleName":"Odd","type":"DocumentType"}`,
			".content":  `{"textScale":1.2,"fileType":"epub"}`,
		}, "Odd", "epub"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			f := newFakeStorage()
			files := notebook("Odd")
			maps.Copy(files, c.files)
			odd := f.doc(t, "odd", files)
			f.publish(t, odd)

			tree := &HashTree{}
			require.True(t, mirror(t, tree, f))
			doc := findDoc(t, tree, "odd")
			require.False(t, doc.Incomplete)
			require.Equal(t, c.name, doc.DocumentName)
			require.Equal(t, c.payloadType, doc.PayloadType)
			require.Equal(t, odd.Files, doc.Files)
			require.False(t, mirror(t, tree, f))
		})
	}
}

func TestMirrorToleratesSubfileCountMismatch(t *testing.T) {
	f := newFakeStorage()
	full := f.doc(t, "doc", notebook("Doc"))
	f.publish(t, full)
	short := NewHashDoc("", "doc", common.DocumentType)
	for _, file := range full.Files[:2] {
		require.NoError(t, short.AddFile(file))
	}
	f.blobs[full.Hash] = docIndex(t, short)

	tree := &HashTree{}
	require.True(t, mirror(t, tree, f))
	doc := findDoc(t, tree, "doc")
	require.False(t, doc.Incomplete)
	require.Equal(t, 3, doc.Subfiles)
	require.Equal(t, full.Files[:2], doc.Files)
	require.Equal(t, "Doc", doc.DocumentName)
	require.Equal(t, "notebook", doc.PayloadType)
	require.False(t, mirror(t, tree, f))
}

func TestMirrorHealsWithUnchangedRoot(t *testing.T) {
	f := newFakeStorage()
	good := f.doc(t, "good", notebook("Good"))
	bad := f.doc(t, "bad", notebook("Bad"))
	f.publish(t, good, bad)
	index := f.blobs[bad.Hash]
	delete(f.blobs, bad.Hash)

	tree := &HashTree{}
	require.True(t, mirror(t, tree, f))
	require.False(t, mirror(t, tree, f))
	require.True(t, findDoc(t, tree, "bad").Incomplete)

	f.blobs[bad.Hash] = index
	require.True(t, mirror(t, tree, f))
	doc := findDoc(t, tree, "bad")
	require.False(t, doc.Incomplete)
	require.Equal(t, "Bad", doc.DocumentName)
	require.Equal(t, "notebook", doc.PayloadType)
	require.Equal(t, bad.Files, doc.Files)

	clean := &HashTree{}
	mirror(t, clean, f)
	require.Equal(t, clean, tree)
	require.False(t, mirror(t, tree, f))
}

func TestMirrorRetryMatchesCleanMirror(t *testing.T) {
	f := newFakeStorage()
	v1 := f.doc(t, "doc", notebook("One"))
	f.publish(t, v1)
	tree := &HashTree{}
	mirror(t, tree, f)

	files := notebook("Two")
	files[".content"] = `{"fileType":"pdf","sizeInBytes":"1234"}`
	v2 := f.doc(t, "doc", files)
	f.publish(t, v2)
	metadataHash := fileHash(t, v2, ".metadata")
	metadata := f.blobs[metadataHash]
	delete(f.blobs, metadataHash)

	// The new content is read before the metadata read fails.
	require.True(t, mirror(t, tree, f))
	doc := findDoc(t, tree, "doc")
	require.True(t, doc.Incomplete)
	require.Equal(t, v2.Hash, doc.Hash)
	require.Equal(t, v2.Size, doc.Size)
	require.Equal(t, v1.Files, doc.Files)
	require.Equal(t, "One", doc.DocumentName)
	require.Equal(t, "notebook", doc.PayloadType)

	f.blobs[metadataHash] = metadata
	require.True(t, mirror(t, tree, f))
	doc = findDoc(t, tree, "doc")
	require.False(t, doc.Incomplete)
	require.Equal(t, "Two", doc.DocumentName)
	require.Equal(t, "pdf", doc.PayloadType)
	require.EqualValues(t, 1234, doc.Size)

	clean := &HashTree{}
	mirror(t, clean, f)
	require.Equal(t, clean, tree)
}

func TestMirrorRetriesIncompleteDocWhenRootChanges(t *testing.T) {
	f := newFakeStorage()
	bad := f.doc(t, "bad", notebook("Bad"))
	f.publish(t, bad)
	index := f.blobs[bad.Hash]
	delete(f.blobs, bad.Hash)
	tree := &HashTree{}
	mirror(t, tree, f)
	require.True(t, findDoc(t, tree, "bad").Incomplete)

	f.blobs[bad.Hash] = index
	f.publish(t, bad, f.doc(t, "other", notebook("Other")))
	require.True(t, mirror(t, tree, f))
	doc := findDoc(t, tree, "bad")
	require.False(t, doc.Incomplete)
	require.Equal(t, "Bad", doc.DocumentName)
	require.Equal(t, bad.Files, doc.Files)
}

func TestRootIndexKeepsIncompleteEntries(t *testing.T) {
	f := newFakeStorage()
	v1 := f.doc(t, "stale", notebook("Stale"))
	f.publish(t, v1)
	tree := &HashTree{}
	mirror(t, tree, f)

	files := notebook("Stale")
	files["/second.rm"] = "more ink"
	v2 := f.doc(t, "stale", files)
	missing := f.doc(t, "missing", notebook("Missing"))
	f.publish(t, v2, missing)
	hidden := map[string][]byte{}
	for _, doc := range []*HashDoc{v2, missing} {
		hidden[doc.Hash] = f.blobs[doc.Hash]
		delete(f.blobs, doc.Hash)
	}
	mirror(t, tree, f)
	require.Len(t, findDoc(t, tree, "stale").Files, 3)
	require.Empty(t, findDoc(t, tree, "missing").Files)

	// The web UI adds a document, rehashes and writes a new root index.
	require.NoError(t, tree.Add(f.doc(t, "added", notebook("Added"))))
	f.publishTree(t, tree)
	root := string(f.blobs[f.root])
	require.Contains(t, root, v2.Line()+"\n")
	require.Contains(t, root, missing.Line()+"\n")

	for hash, index := range hidden {
		f.blobs[hash] = index
	}
	require.True(t, mirror(t, tree, f))
	clean := &HashTree{}
	mirror(t, clean, f)
	for _, healed := range []*HashTree{tree, clean} {
		require.Len(t, healed.Docs, 3)
		for _, doc := range healed.Docs {
			require.False(t, doc.Incomplete, doc.EntryName)
		}
		require.Equal(t, v2.Files, findDoc(t, healed, "stale").Files)
		require.Equal(t, missing.Files, findDoc(t, healed, "missing").Files)
	}
}

func TestIncompleteSurvivesCache(t *testing.T) {
	f := newFakeStorage()
	good := f.doc(t, "good", notebook("Good"))
	bad := f.doc(t, "bad", notebook("Bad"))
	f.publish(t, good, bad)
	delete(f.blobs, bad.Hash)
	tree := &HashTree{}
	mirror(t, tree, f)

	cache := filepath.Join(t.TempDir(), ".tree")
	require.NoError(t, tree.Save(cache))
	raw, err := os.ReadFile(cache)
	require.NoError(t, err)
	var saved struct{ Docs []map[string]any }
	require.NoError(t, json.Unmarshal(raw, &saved))
	require.Len(t, saved.Docs, 2)
	for _, doc := range saved.Docs {
		if doc["EntryName"] == "bad" {
			require.Equal(t, true, doc["Incomplete"])
		} else {
			require.NotContains(t, doc, "Incomplete")
		}
	}

	loaded, err := LoadTree(cache)
	require.NoError(t, err)
	require.Equal(t, tree, loaded)
}
