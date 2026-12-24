package fs

import (
	"encoding/json"
	"io"
	"os"
	"path"
	"strconv"
	"strings"
	"testing"

	"github.com/ddvk/rmfakecloud/internal/config"
	"github.com/ddvk/rmfakecloud/internal/storage/models"
)

const testUID = "test"

// fakeTablet uploads blobs and root indexes the way the tablet does
type fakeTablet struct {
	t    *testing.T
	fs   *FileSystemStorage
	docs []*models.HashEntry
}

func newFakeTablet(t *testing.T) *fakeTablet {
	fs := NewStorage(&config.Config{DataDir: t.TempDir(), HashSchemaVersion: "3"})
	if err := os.MkdirAll(fs.getUserBlobPath(testUID), 0700); err != nil {
		t.Fatal(err)
	}
	return &fakeTablet{t: t, fs: fs}
}

func (f *fakeTablet) put(hash, content string) {
	f.t.Helper()
	if err := f.fs.BlobStorage(testUID).Write(hash, strings.NewReader(content)); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fakeTablet) hash(entries []*models.HashEntry) string {
	f.t.Helper()
	hash, err := models.HashEntries(entries)
	if err != nil {
		f.t.Fatal(err)
	}
	return hash
}

// setDoc adds or replaces a pdf document, returning its line in the root index.
// sizeInBytes differs from the size of all the files, which the index uses.
func (f *fakeTablet) setDoc(id, pdf, contentExtra string) string {
	f.t.Helper()
	files := []*models.HashEntry{}
	size := int64(0)
	index := "3\n"
	for _, file := range [][2]string{
		{".content", `{"fileType":"pdf","sizeInBytes":"` + strconv.Itoa(len(pdf)) + `"` + contentExtra + `}`},
		{".metadata", `{"visibleName":"` + id + `","type":"DocumentType"}`},
		{".pdf", pdf},
	} {
		hash, n, err := models.Hash(strings.NewReader(file[1]))
		if err != nil {
			f.t.Fatal(err)
		}
		f.put(hash, file[1])
		entry := models.NewHashEntry(hash, id+file[0], n)
		files = append(files, entry)
		index += entry.Line() + "\n"
		size += n
	}
	doc := &models.HashEntry{Hash: f.hash(files), EntryName: id, Subfiles: len(files), Size: size}
	f.put(doc.Hash, index)

	for i, d := range f.docs {
		if d.EntryName == id {
			f.docs = append(f.docs[:i], f.docs[i+1:]...)
			break
		}
	}
	f.docs = append(f.docs, doc)
	return rootLine(doc)
}

func rootLine(d *models.HashEntry) string {
	return d.Hash + ":80000000:" + d.EntryName + ":" + strconv.Itoa(d.Subfiles) + ":" + strconv.FormatInt(d.Size, 10)
}

func (f *fakeTablet) sync() {
	f.t.Helper()
	hash := f.hash(f.docs)
	index := "3\n"
	for _, d := range f.docs {
		index += rootLine(d) + "\n"
	}
	f.put(hash, index)
	blobs := f.fs.BlobStorage(testUID)
	_, gen, err := blobs.GetRootIndex()
	if err != nil {
		f.t.Fatal(err)
	}
	if _, err := blobs.WriteRootIndex(gen, hash); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fakeTablet) cachedTree() *models.HashTree {
	f.t.Helper()
	tree, err := f.fs.GetCachedTree(testUID)
	if err != nil {
		f.t.Fatal(err)
	}
	return tree
}

// setCachedSizes changes the cached sizes of all documents and their files
func (f *fakeTablet) setCachedSizes(size int64) {
	f.t.Helper()
	tree := f.cachedTree()
	for _, doc := range tree.Docs {
		doc.Size = size
	}
	if err := f.fs.SaveCachedTree(testUID, tree); err != nil {
		f.t.Fatal(err)
	}
	f.setCachedFileSizes(size)
}

func (f *fakeTablet) setCachedFileSizes(size int64) {
	f.t.Helper()
	tree := f.cachedTree()
	for _, doc := range tree.Docs {
		for _, file := range doc.Files {
			file.Size = size
		}
	}
	if err := f.fs.SaveCachedTree(testUID, tree); err != nil {
		f.t.Fatal(err)
	}
}

// removeCacheVersion makes the cached tree look like one from an older version
func (f *fakeTablet) removeCacheVersion() {
	f.t.Helper()
	cachePath := path.Join(f.fs.getUserPath(testUID), cachedTreeName)
	content, err := os.ReadFile(cachePath)
	if err != nil {
		f.t.Fatal(err)
	}
	tree := map[string]any{}
	if err := json.Unmarshal(content, &tree); err != nil {
		f.t.Fatal(err)
	}
	delete(tree, "CacheVersion")
	if content, err = json.Marshal(tree); err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(cachePath, content, 0600); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fakeTablet) checkCachedFileSize(name string, want int) {
	f.t.Helper()
	for _, doc := range f.cachedTree().Docs {
		for _, file := range doc.Files {
			if file.EntryName == name {
				if file.Size != int64(want) {
					f.t.Errorf("cached size of %s: got %d, want %d", name, file.Size, want)
				}
				return
			}
		}
	}
	f.t.Errorf("%s is not in the cached tree", name)
}

// uploadToServer adds a document on the server, which rewrites the root index
func (f *fakeTablet) uploadToServer() {
	f.t.Helper()
	_, err := f.fs.CreateBlobDocument(testUID, "new.pdf", "", strings.NewReader("new pdf"))
	if err != nil {
		f.t.Fatal(err)
	}
}

func (f *fakeTablet) read(hash string) string {
	f.t.Helper()
	r, err := f.fs.BlobStorage(testUID).GetReader(hash)
	if err != nil {
		f.t.Fatal(err)
	}
	defer r.Close()
	content, err := io.ReadAll(r)
	if err != nil {
		f.t.Fatal(err)
	}
	return string(content)
}

func (f *fakeTablet) rootIndex() string {
	f.t.Helper()
	hash, _, err := f.fs.BlobStorage(testUID).GetRootIndex()
	if err != nil {
		f.t.Fatal(err)
	}
	return f.read(hash)
}

// checkIndexSizes compares the sizes in both indexes with the stored files
func (f *fakeTablet) checkIndexSizes(id string) {
	f.t.Helper()
	for _, line := range strings.Split(f.rootIndex(), "\n") {
		doc := strings.Split(line, ":")
		if len(doc) != 5 || doc[2] != id {
			continue
		}
		total := 0
		for _, line := range strings.Split(strings.TrimSpace(f.read(doc[0])), "\n")[1:] {
			file := strings.Split(line, ":")
			size := len(f.read(file[0]))
			if file[4] != strconv.Itoa(size) {
				f.t.Errorf("size of %s in the document index: got %s, want %d", file[2], file[4], size)
			}
			total += size
		}
		if doc[4] != strconv.Itoa(total) {
			f.t.Errorf("size of %s in the root index: got %s, want %d", id, doc[4], total)
		}
		return
	}
	f.t.Errorf("%s is not in the root index", id)
}

func (f *fakeTablet) checkRootHas(line string) {
	f.t.Helper()
	if index := f.rootIndex(); !strings.Contains(index, line+"\n") {
		f.t.Errorf("root index changed the tablet's entry\nwant: %s\nroot index:\n%s", line, index)
	}
}

// Firmware 3.29 logs "mismatched size" for documents whose size in the root
// index differs from its own, and then uploads their indexes again.

func TestUploadKeepsSizes(t *testing.T) {
	tablet := newFakeTablet(t)
	line := tablet.setDoc("doc1", "a pdf", "")
	tablet.sync()

	tablet.uploadToServer()
	tablet.checkRootHas(line)
}

func TestRenameUpdatesSizes(t *testing.T) {
	tablet := newFakeTablet(t)
	tablet.setDoc("doc1", "a pdf", "")
	tablet.sync()

	if err := tablet.fs.UpdateBlobDocument(testUID, "doc1", "a longer name", ""); err != nil {
		t.Fatal(err)
	}
	tablet.checkIndexSizes("doc1")
}

func TestCachedTreeIsUsed(t *testing.T) {
	tablet := newFakeTablet(t)
	tablet.setDoc("doc1", "a pdf", "")
	tablet.sync()
	tablet.setCachedSizes(1)

	tablet.checkCachedFileSize("doc1.pdf", 1)
}

// Trees cached by older versions have wrong sizes.
func TestOldCachedTreeIsReadAgain(t *testing.T) {
	tablet := newFakeTablet(t)
	line := tablet.setDoc("doc1", "a pdf", "")
	tablet.sync()
	tablet.setCachedFileSizes(1)
	tablet.removeCacheVersion()

	tablet.checkCachedFileSize("doc1.pdf", len("a pdf"))
	tablet.uploadToServer()
	tablet.checkRootHas(line)
}

func TestOldCachedTreeKeepsUnreadableDocuments(t *testing.T) {
	tablet := newFakeTablet(t)
	line := tablet.setDoc("doc1", "a pdf", "")
	tablet.sync()
	tablet.cachedTree()
	tablet.removeCacheVersion()

	index := path.Join(tablet.fs.getUserBlobPath(testUID), strings.Split(line, ":")[0])
	if err := os.Rename(index, index+".away"); err != nil {
		t.Fatal(err)
	}
	tablet.cachedTree()
	if err := os.Rename(index+".away", index); err != nil {
		t.Fatal(err)
	}

	tablet.uploadToServer()
	tablet.checkRootHas(line)
}

// Older versions wrote wrong sizes to the root index.
func TestWrongRootIndexIsCorrected(t *testing.T) {
	tablet := newFakeTablet(t)
	tablet.setDoc("doc1", "a pdf", "")
	tablet.docs[0].Size = 1
	tablet.sync()

	tablet.uploadToServer()
	tablet.checkIndexSizes("doc1")
}

func TestCorrectedDocumentIndexIsReadAgain(t *testing.T) {
	tablet := newFakeTablet(t)
	line := tablet.setDoc("doc1", "a pdf", "")
	hash := strings.Split(line, ":")[0]
	index := tablet.read(hash)
	tablet.put(hash, strings.Replace(index, "doc1.pdf:0:5", "doc1.pdf:0:1", 1))
	tablet.sync()
	tablet.checkCachedFileSize("doc1.pdf", 1)

	tablet.put(hash, index)
	tablet.sync()
	tablet.checkCachedFileSize("doc1.pdf", len("a pdf"))
}

func TestSyncCorrectsCachedSizes(t *testing.T) {
	tablet := newFakeTablet(t)
	line := tablet.setDoc("doc1", "a pdf", "")
	tablet.sync()
	tablet.setCachedSizes(5)

	tablet.setDoc("doc2", "another pdf", "")
	tablet.sync()

	tablet.uploadToServer()
	tablet.checkRootHas(line)
}

func TestSyncWithSameRootHashCorrectsCachedSizes(t *testing.T) {
	tablet := newFakeTablet(t)
	line := tablet.setDoc("doc1", "a pdf", "")
	tablet.sync()
	tablet.setCachedSizes(1)

	tablet.sync()
	tablet.checkCachedFileSize("doc1.pdf", len("a pdf"))

	tablet.uploadToServer()
	tablet.checkRootHas(line)
}

func TestServerChangeDuringSyncKeepsSizes(t *testing.T) {
	tablet := newFakeTablet(t)
	tablet.setDoc("doc1", "a pdf", "")
	tablet.sync()
	outdated := tablet.cachedTree()

	line := tablet.setDoc("doc1", "a longer pdf", "")
	tablet.sync()
	err := updateTree(outdated, tablet.fs.BlobStorage(testUID), func(tree *models.HashTree) error {
		return tree.Rehash()
	})
	if err != nil {
		t.Fatal(err)
	}
	tablet.checkRootHas(line)
}

// relinkfile15 restores documents from old root indexes this way
func TestRestoredDocumentHasCorrectSize(t *testing.T) {
	tablet := newFakeTablet(t)
	tablet.setDoc("doc1", "a pdf", "")
	tablet.docs[0].Size = 1
	tablet.sync()
	blobs := tablet.fs.BlobStorage(testUID)
	oldRoot, _, err := blobs.GetRootIndex()
	if err != nil {
		t.Fatal(err)
	}
	tablet.docs = nil
	tablet.setDoc("doc2", "another pdf", "")
	tablet.sync()

	history := models.RootHistory{Hash: oldRoot}
	old, err := history.GetHashTree(blobs)
	if err != nil {
		t.Fatal(err)
	}
	err = updateTree(tablet.cachedTree(), blobs, func(tree *models.HashTree) error {
		return tree.Add(old.Docs[0])
	})
	if err != nil {
		t.Fatal(err)
	}
	tablet.checkIndexSizes("doc1")
}

func TestChangedFileUpdatesItsSize(t *testing.T) {
	tablet := newFakeTablet(t)
	tablet.setDoc("doc1", "a pdf", "")
	tablet.sync()
	tablet.cachedTree()

	tablet.setDoc("doc1", "a longer pdf", "")
	tablet.sync()
	tablet.checkCachedFileSize("doc1.pdf", len("a longer pdf"))
}

func TestChangedDocumentCorrectsCachedFileSizes(t *testing.T) {
	tablet := newFakeTablet(t)
	tablet.setDoc("doc1", "a pdf", "")
	tablet.sync()
	tablet.setCachedFileSizes(1)

	tablet.setDoc("doc1", "a pdf", `,"pageCount":1`)
	tablet.sync()
	tablet.checkCachedFileSize("doc1.pdf", len("a pdf"))
}
