package fs

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"runtime"
	"strings"
	"sync"
	"testing"
	"testing/iotest"
	"time"

	"github.com/danjacques/gofslock/fslock"
	"github.com/ddvk/rmfakecloud/internal/common"
	"github.com/ddvk/rmfakecloud/internal/config"
	"github.com/ddvk/rmfakecloud/internal/model"
	"github.com/ddvk/rmfakecloud/internal/storage/models"
	"github.com/stretchr/testify/require"
)

const blobUser = "alice"

func newBlobStorage(t *testing.T) (*FileSystemStorage, *LocalBlobStorage) {
	t.Helper()
	store := NewStorage(&config.Config{DataDir: t.TempDir()})
	require.NoError(t, store.RegisterUser(&model.User{ID: blobUser, Sync15: true}))
	return store, store.BlobStorage(blobUser)
}

func rootHash(t *testing.T, n int) string {
	t.Helper()
	hash, _, err := models.Hash(strings.NewReader(fmt.Sprint(n)))
	require.NoError(t, err)
	return hash
}

func newDoc(t *testing.T, blobs *LocalBlobStorage, id string, files map[string]string) (*models.HashDoc, []byte) {
	t.Helper()
	doc := models.NewHashDoc("", id, common.DocumentType)
	for suffix, data := range files {
		hash, size, err := models.Hash(strings.NewReader(data))
		require.NoError(t, err)
		require.NoError(t, blobs.Write(hash, strings.NewReader(data)))
		require.NoError(t, doc.AddFile(models.NewHashEntry(hash, id+suffix, size)))
	}
	r, err := doc.IndexReader()
	require.NoError(t, err)
	defer r.Close()
	index, err := io.ReadAll(r)
	require.NoError(t, err)
	return doc, index
}

func publishRoot(t *testing.T, blobs *LocalBlobStorage, docs ...*models.HashDoc) {
	t.Helper()
	tree := &models.HashTree{}
	for _, doc := range docs {
		require.NoError(t, tree.Add(doc))
	}
	root, err := tree.RootIndex()
	require.NoError(t, err)
	defer root.Close()
	require.NoError(t, blobs.Write(tree.Hash, root))
	_, gen, err := blobs.GetRootIndex()
	require.NoError(t, err)
	_, err = blobs.WriteRootIndex(gen, tree.Hash)
	require.NoError(t, err)
}

func readBlob(t *testing.T, blobs *LocalBlobStorage, hash string) string {
	t.Helper()
	r, err := blobs.GetReader(hash)
	require.NoError(t, err)
	defer r.Close()
	data, err := io.ReadAll(r)
	require.NoError(t, err)
	return string(data)
}

func blobFiles(t *testing.T, store *FileSystemStorage) []string {
	t.Helper()
	entries, err := os.ReadDir(store.getUserBlobPath(blobUser))
	require.NoError(t, err)
	names := make([]string, len(entries))
	for i, entry := range entries {
		names[i] = entry.Name()
	}
	return names
}

func TestRootIndexWithoutHistory(t *testing.T) {
	store, blobs := newBlobStorage(t)

	_, _, _, _, err := store.LoadBlob(blobUser, rootBlob)
	require.Equal(t, ErrorNotFound, err)
	hash, gen, err := blobs.GetRootIndex()
	require.NoError(t, err)
	require.Empty(t, hash)
	require.Zero(t, gen)
	tree, err := store.GetCachedTree(blobUser)
	require.NoError(t, err)
	require.Empty(t, tree.Docs)

	gen, err = blobs.WriteRootIndex(0, rootHash(t, 1))
	require.NoError(t, err)
	require.EqualValues(t, 1, gen)
	hash, gen, err = blobs.GetRootIndex()
	require.NoError(t, err)
	require.Equal(t, rootHash(t, 1), hash)
	require.EqualValues(t, 1, gen)
}

func TestRootIndexSpinningReadersAndWriter(t *testing.T) {
	store, blobs := newBlobStorage(t)
	const readers, writes = 64, 50

	gen, err := blobs.WriteRootIndex(0, rootHash(t, 0))
	require.NoError(t, err)

	done := make(chan struct{})
	var started, wg sync.WaitGroup
	started.Add(readers)
	wg.Add(readers)
	for range readers {
		go func() {
			defer wg.Done()
			for n := 0; ; n++ {
				hash, _, err := blobs.GetRootIndex()
				if n == 0 {
					started.Done()
					// on a single P a spinning reader would delay the others by a time slice each
					runtime.Gosched()
				}
				if err != nil || len(hash) != 64 {
					t.Errorf("read root: %q %v", hash, err)
					return
				}
				select {
				case <-done:
					return
				default:
				}
			}
		}()
	}
	started.Wait()
	for i := 1; i <= writes; i++ {
		gen, err = blobs.WriteRootIndex(gen, rootHash(t, i))
		if err != nil {
			t.Errorf("write root %d: %v", i, err)
			break
		}
	}
	close(done)
	wg.Wait()

	hash, last, err := blobs.GetRootIndex()
	require.NoError(t, err)
	require.Equal(t, rootHash(t, writes), hash)
	require.EqualValues(t, writes+1, last)
	require.ElementsMatch(t, []string{historyFile, rootBlob}, blobFiles(t, store))
}

func TestOpenRootSurvivesRootWrite(t *testing.T) {
	store, blobs := newBlobStorage(t)
	gen, err := blobs.WriteRootIndex(0, rootHash(t, 1))
	require.NoError(t, err)
	r, _, _, _, err := store.LoadBlob(blobUser, rootBlob)
	require.NoError(t, err)
	defer r.Close()
	_, open := r.(*os.File)
	require.False(t, open)

	_, err = blobs.WriteRootIndex(gen, rootHash(t, 2))
	require.NoError(t, err)
	old, err := io.ReadAll(r)
	require.NoError(t, err)
	require.Equal(t, rootHash(t, 1), string(old))
	hash, _, err := blobs.GetRootIndex()
	require.NoError(t, err)
	require.Equal(t, rootHash(t, 2), hash)
}

func TestStalledRootUploadHoldsNoLock(t *testing.T) {
	store, blobs := newBlobStorage(t)
	gen, err := blobs.WriteRootIndex(0, rootHash(t, 1))
	require.NoError(t, err)
	body, stalled := io.Pipe()
	done := make(chan error, 1)
	go func() {
		_, err := store.StoreBlob(blobUser, rootBlob, body, gen)
		done <- err
	}()
	_, err = stalled.Write([]byte(rootHash(t, 2)[:10]))
	require.NoError(t, err)
	hash, _, err := blobs.GetRootIndex()
	require.NoError(t, err)
	require.Equal(t, rootHash(t, 1), hash)
	stalled.CloseWithError(errors.New("client went away"))
	require.Error(t, <-done)

	_, err = store.StoreBlob(blobUser, rootBlob, strings.NewReader(strings.Repeat("a", maxRootSize+1)), gen)
	require.Error(t, err)
	hash, _, err = blobs.GetRootIndex()
	require.NoError(t, err)
	require.Equal(t, rootHash(t, 1), hash)
}

func TestRootChangedRunsAfterUnlock(t *testing.T) {
	store, blobs := newBlobStorage(t)
	var seen string
	store.OnRootChanged = func(uid string) {
		seen, _, _ = store.BlobStorage(uid).GetRootIndex()
	}
	_, err := blobs.WriteRootIndex(0, rootHash(t, 1))
	require.NoError(t, err)
	require.Equal(t, rootHash(t, 1), seen)
}

func TestHistoryLockHeldElsewhere(t *testing.T) {
	store, blobs := newBlobStorage(t)
	gen, err := blobs.WriteRootIndex(0, rootHash(t, 1))
	require.NoError(t, err)
	timeout := historyLockTimeout
	historyLockTimeout = 20 * time.Millisecond
	t.Cleanup(func() { historyLockTimeout = timeout })

	// stands in for another process holding the file lock
	foreign, err := fslock.Lock(path.Join(store.getUserBlobPath(blobUser), historyFile))
	require.NoError(t, err)
	_, err = blobs.WriteRootIndex(gen, rootHash(t, 2))
	require.Equal(t, fslock.ErrLockHeld, err)
	_, _, err = blobs.GetRootIndex()
	require.Equal(t, fslock.ErrLockHeld, err)
	require.NoError(t, foreign.Unlock())

	_, err = blobs.WriteRootIndex(gen, rootHash(t, 2))
	require.NoError(t, err)
	hash, _, err := blobs.GetRootIndex()
	require.NoError(t, err)
	require.Equal(t, rootHash(t, 2), hash)
}

func TestBlobIsInvisibleUntilWritten(t *testing.T) {
	store, blobs := newBlobStorage(t)
	pr, pw := io.Pipe()
	written := make(chan error, 1)
	go func() { written <- blobs.Write("blob", pr) }()

	_, err := pw.Write([]byte("half"))
	require.NoError(t, err)
	_, _, _, _, err = store.LoadBlob(blobUser, "blob")
	require.Equal(t, ErrorNotFound, err)

	_, err = pw.Write([]byte(" done"))
	require.NoError(t, err)
	require.NoError(t, pw.Close())
	require.NoError(t, <-written)
	require.Equal(t, "half done", readBlob(t, blobs, "blob"))
	require.Equal(t, []string{"blob"}, blobFiles(t, store))
}

func TestFailedWriteKeepsOldBlobAndNoTempFile(t *testing.T) {
	store, blobs := newBlobStorage(t)
	require.NoError(t, blobs.Write("blob", strings.NewReader("old")))

	aborted := io.MultiReader(strings.NewReader("new"), iotest.ErrReader(errors.New("upload aborted")))
	require.Error(t, blobs.Write("blob", aborted))
	require.Equal(t, "old", readBlob(t, blobs, "blob"))

	// a directory in place of the blob makes the final rename fail
	require.NoError(t, os.Mkdir(path.Join(store.getUserBlobPath(blobUser), "dir"), 0700))
	require.Error(t, blobs.Write("dir", strings.NewReader("data")))

	require.ElementsMatch(t, []string{"blob", "dir"}, blobFiles(t, store))
}

func TestRenameDocWithUnparseableContent(t *testing.T) {
	store, blobs := newBlobStorage(t)
	const id = "doc"
	v1, index := newDoc(t, blobs, id, map[string]string{
		".metadata": `{"visibleName":"Notes","type":"DocumentType"}`,
		".content":  "{not json",
		"/page.rm":  "ink",
	})
	require.NoError(t, blobs.Write(v1.Hash, bytes.NewReader(index)))
	publishRoot(t, blobs, v1)

	require.NoError(t, store.UpdateBlobDocument(blobUser, id, "Renamed", ""))

	tree := &models.HashTree{}
	_, err := tree.Mirror(blobs)
	require.NoError(t, err)
	doc, err := tree.FindDoc(id)
	require.NoError(t, err)
	require.False(t, doc.Incomplete)
	require.NotEqual(t, v1.Hash, doc.Hash)
	require.Equal(t, "Renamed", doc.DocumentName)
	require.Len(t, doc.Files, 3)
	for i, file := range doc.Files {
		require.Equal(t, v1.Files[i].EntryName, file.EntryName)
		if !file.IsMetadata() {
			require.Equal(t, v1.Files[i].Hash, file.Hash)
		}
	}
}

func TestIncompleteDocSurvivesTreeUpdate(t *testing.T) {
	store, blobs := newBlobStorage(t)
	const id = "doc"
	files := map[string]string{
		".metadata": `{"visibleName":"Notes","type":"DocumentType"}`,
		".content":  `{"fileType":"notebook"}`,
		"/first.rm": "ink",
	}
	v1, index := newDoc(t, blobs, id, files)
	require.NoError(t, blobs.Write(v1.Hash, bytes.NewReader(index)))
	publishRoot(t, blobs, v1)
	tree, err := store.GetCachedTree(blobUser)
	require.NoError(t, err)
	require.Len(t, tree.Docs, 1)
	require.False(t, tree.Docs[0].Incomplete)

	// The root already points at a document index that is not uploaded yet.
	files["/second.rm"] = "more ink"
	v2, index := newDoc(t, blobs, id, files)
	publishRoot(t, blobs, v2)
	tree, err = store.GetCachedTree(blobUser)
	require.NoError(t, err)
	doc, err := tree.FindDoc(id)
	require.NoError(t, err)
	require.True(t, doc.Incomplete)
	require.Equal(t, v2.Hash, doc.Hash)

	rootBefore, genBefore, err := blobs.GetRootIndex()
	require.NoError(t, err)
	require.ErrorContains(t, store.UpdateBlobDocument(blobUser, id, "Renamed", ""), "missing or unreadable")
	rootAfter, genAfter, err := blobs.GetRootIndex()
	require.NoError(t, err)
	require.Equal(t, rootBefore, rootAfter)
	require.Equal(t, genBefore, genAfter)
	folder, err := store.CreateBlobFolder(blobUser, "Folder", "")
	require.NoError(t, err)
	hash, _, err := blobs.GetRootIndex()
	require.NoError(t, err)
	r, err := blobs.GetReader(hash)
	require.NoError(t, err)
	root, err := io.ReadAll(r)
	r.Close()
	require.NoError(t, err)
	require.Contains(t, string(root), v2.Line()+"\n")

	require.NoError(t, blobs.Write(v2.Hash, bytes.NewReader(index)))
	tree, err = store.GetCachedTree(blobUser)
	require.NoError(t, err)
	require.Len(t, tree.Docs, 2)
	_, err = tree.FindDoc(folder.ID)
	require.NoError(t, err)
	doc, err = tree.FindDoc(id)
	require.NoError(t, err)
	require.False(t, doc.Incomplete)
	require.Equal(t, "Notes", doc.DocumentName)
	require.Len(t, doc.Files, 4)

	cached, err := models.LoadTree(path.Join(store.getUserPath(blobUser), cachedTreeName))
	require.NoError(t, err)
	doc, err = cached.FindDoc(id)
	require.NoError(t, err)
	require.False(t, doc.Incomplete)
}
