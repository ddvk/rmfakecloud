package app

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ddvk/rmfakecloud/internal/common"
	"github.com/ddvk/rmfakecloud/internal/config"
	"github.com/ddvk/rmfakecloud/internal/model"
	"github.com/ddvk/rmfakecloud/internal/search"
	"github.com/ddvk/rmfakecloud/internal/search/testdata"
	"github.com/ddvk/rmfakecloud/internal/storage/fs"
	"github.com/ddvk/rmfakecloud/internal/storage/models"
	"github.com/ddvk/rmfakecloud/internal/ui"
	"github.com/golang-jwt/jwt/v4"
	"github.com/stretchr/testify/require"
)

const (
	notebookID = "11111111-1111-4111-8111-111111111111"
	firstPage  = "22222222-2222-4222-8222-222222222222"
	secondPage = "33333333-3333-4333-8333-333333333333"
	otherID    = "44444444-4444-4444-8444-444444444444"
	pageURL    = "/search/v1/" + notebookID + "/" + firstPage
	deltaURL   = "/search/v1/delta"
	webURL     = "/ui/api/handwriting-search"
)

var content = fmt.Sprintf(`{"fileType":"notebook","cPages":{"pages":[{"id":%q},{"id":%q}]}}`, firstPage, secondPage)

type searchTest struct {
	t     *testing.T
	app   App
	cfg   *config.Config
	store *fs.FileSystemStorage
	web   string
	token string
	calls atomic.Int32
	lang  atomic.Value
	mu    sync.Mutex
	langs []string
}

// onCall may block, or replace the recognition response with a non-zero status.
func newSearchTest(t *testing.T, onCall func(call int32, lang string) (int, string)) *searchTest {
	s := &searchTest{t: t}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Configuration struct{ Lang string } }
		json.NewDecoder(r.Body).Decode(&req)
		s.lang.Store(req.Configuration.Lang)
		s.mu.Lock()
		s.langs = append(s.langs, req.Configuration.Lang)
		s.mu.Unlock()
		status, body := http.StatusOK, testdata.JIIX
		if n := s.calls.Add(1); onCall != nil {
			if code, text := onCall(n, req.Configuration.Lang); code != 0 {
				status, body = code, text
			}
		}
		w.WriteHeader(status)
		io.WriteString(w, body)
	}))
	t.Cleanup(server.Close)
	s.cfg = &config.Config{
		DataDir: t.TempDir(), JWTSecretKey: []byte("local-test"),
		HWRHost: server.URL, HWRApplicationKey: "test", HWRHmac: "test",
	}
	s.store = fs.NewStorage(s.cfg)
	for _, user := range []*model.User{
		{ID: "alice", Sync15: true, AdditionalScopes: []string{"custom hws"}},
		{ID: "bob", Sync15: true, HandwritingSearch: true},
	} {
		require.NoError(t, s.store.RegisterUser(user))
	}
	s.app = NewApp(s.cfg)
	t.Cleanup(func() { s.app.search.Stop() })
	var err error
	s.web, err = common.SignClaims(&ui.WebUserClaims{
		UserID: "alice", RegisteredClaims: jwt.RegisteredClaims{Audience: []string{ui.WebUsage}},
	}, s.cfg.JWTSecretKey)
	require.NoError(t, err)
	s.token = s.refresh("alice", false)
	return s
}

func (s *searchTest) request(method, path, token, body, tag string, status int) *httptest.ResponseRecorder {
	s.t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if tag != "" {
		req.Header.Set("If-None-Match", tag)
	}
	if path == deltaURL {
		req.Header.Set("rm-expect-version", "2")
	}
	res := httptest.NewRecorder()
	s.app.router.ServeHTTP(res, req)
	require.Equal(s.t, status, res.Code, "%s %s: %s", method, path, res.Body.String())
	return res
}

func (s *searchTest) refresh(uid string, enabled bool) string {
	s.t.Helper()
	device, err := common.SignClaims(&DeviceClaims{UserID: uid}, s.cfg.JWTSecretKey)
	require.NoError(s.t, err)
	token := s.request("POST", "/token/json/2/user/new", device, "", "", 200).Body.String()
	var claims UserClaims
	require.NoError(s.t, common.ClaimsFromToken(&claims, token, s.cfg.JWTSecretKey))
	require.Equal(s.t, enabled, slices.Contains(strings.Fields(claims.Scopes), "hws"))
	return token
}

func (s *searchTest) enable() {
	s.request("PUT", webURL, s.web, `{"enabled":true}`, "", 200)
	s.token = s.refresh("alice", true)
}

// The web switch and a sync each schedule a pass; a restart schedules exactly one.
func (s *searchTest) restartEnabled() {
	s.t.Helper()
	s.app.search.Stop()
	user, err := s.store.GetUser("alice")
	require.NoError(s.t, err)
	user.HandwritingSearch = true
	require.NoError(s.t, s.store.UpdateUser(user))
	s.app = NewApp(s.cfg)
	s.token = s.refresh("alice", true)
}

// Publish synthetic notebook blobs through the same v3 root endpoint used by
// the tablet. These are real hash indexes, not mocked results of GetCachedTree.
func (s *searchTest) notebook(uid, id, content string, first, second []byte) *models.HashDoc {
	s.t.Helper()
	blobs := s.store.BlobStorage(uid)
	doc := models.NewHashDoc("", id, common.DocumentType)
	add := func(name string, data []byte) {
		hash, size, err := models.Hash(bytes.NewReader(data))
		require.NoError(s.t, err)
		require.NoError(s.t, blobs.Write(hash, bytes.NewReader(data)))
		require.NoError(s.t, doc.AddFile(models.NewHashEntry(hash, name, size)))
	}
	add(id+".metadata", []byte(`{"type":"DocumentType"}`))
	add(id+".content", []byte(content))
	if first != nil {
		add(id+"/"+firstPage+".rm", first)
	}
	if second != nil {
		add(id+"/"+secondPage+".rm", second)
	}
	index, err := doc.IndexReader()
	require.NoError(s.t, err)
	defer index.Close()
	require.NoError(s.t, blobs.Write(doc.Hash, index))
	return doc
}

func (s *searchTest) syncAs(uid, token string, docs ...*models.HashDoc) {
	s.t.Helper()
	tree := &models.HashTree{SchemaVersion: "3"}
	for _, doc := range docs {
		require.NoError(s.t, tree.Add(doc))
	}
	root, err := tree.RootIndex()
	require.NoError(s.t, err)
	defer root.Close()
	require.NoError(s.t, s.store.BlobStorage(uid).Write(tree.Hash, root))
	s.publishAs(uid, token, tree.Hash)
}

func (s *searchTest) sync(first, second []byte) {
	s.t.Helper()
	s.syncAs("alice", s.token, s.notebook("alice", notebookID, content, first, second))
}

func (s *searchTest) publishAs(uid, token, hash string) {
	s.t.Helper()
	_, gen, err := s.store.BlobStorage(uid).GetRootIndex()
	require.NoError(s.t, err)
	s.request("PUT", "/sync/v3/root", token, fmt.Sprintf(`{"hash":%q,"generation":%d}`, hash, gen), "", 200)
}

func (s *searchTest) publish(hash string) {
	s.t.Helper()
	s.publishAs("alice", s.token, hash)
}

func (s *searchTest) waitFor(uid string, generation int64, pages int) {
	s.t.Helper()
	require.Eventually(s.t, func() bool {
		gen, changes, err := s.app.search.Delta(uid, 0)
		return err == nil && gen == generation && len(changes) == pages
	}, 5*time.Second, 10*time.Millisecond)
}

func (s *searchTest) wait(generation int64, pages int) {
	s.t.Helper()
	s.waitFor("alice", generation, pages)
}

func (s *searchTest) await(event <-chan struct{}) {
	s.t.Helper()
	select {
	case <-event:
	case <-time.After(5 * time.Second):
		s.t.Fatal("timed out")
	}
}

func (s *searchTest) order() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.langs)
}

func (s *searchTest) german(uid string) string {
	s.t.Helper()
	user, err := s.store.GetUser(uid)
	require.NoError(s.t, err)
	user.HandwritingSearchLang = "de_DE"
	require.NoError(s.t, s.store.UpdateUser(user))
	return s.refresh(uid, true)
}

// Two bob syncs prove every earlier schedule has been reconciled.
func (s *searchTest) settle() {
	s.t.Helper()
	token := s.refresh("bob", true)
	var docs []*models.HashDoc
	for _, id := range []string{otherID, notebookID} {
		docs = append(docs, s.notebook("bob", id, content, nil, nil))
		s.syncAs("bob", token, docs...)
		s.waitFor("bob", 0, 0)
	}
}

func newBlockedSearch(t *testing.T) (s *searchTest, release func()) {
	started := make(chan struct{})
	resume := make(chan struct{})
	s = newSearchTest(t, func(call int32, _ string) (int, string) {
		if call == 1 {
			close(started)
			<-resume
		}
		return 0, ""
	})
	release = sync.OnceFunc(func() { close(resume) })
	t.Cleanup(release)
	s.sync(testdata.Notebook(1150), nil)
	s.restartEnabled()
	s.await(started)
	return s, release
}

func TestHandwritingSearch(t *testing.T) {
	s := newSearchTest(t, nil)
	s.request("GET", webURL, "", "", "", 401)
	s.request("GET", deltaURL, "", "", "", 401)
	s.request("GET", pageURL, s.token, "", "", 403)
	settings := s.request("GET", "/search/v1/settings", s.token, "", "", 200)
	require.JSONEq(t, `{"searchEnabled":false}`, settings.Body.String())
	web := s.request("GET", webURL, s.web, "", "", 200)
	require.JSONEq(t, fmt.Sprintf(`{"enabled":false,"available":true,"host":%q,"lang":"","defaultLang":"en_US"}`, strings.TrimPrefix(s.cfg.HWRHost, "http://")), web.Body.String())
	s.sync(testdata.Notebook(1150), testdata.Notebook(1151))
	require.Zero(t, s.calls.Load())

	s.enable()
	settings = s.request("GET", "/search/v1/settings", s.token, "", "", 200)
	require.JSONEq(t, `{"searchEnabled":true}`, settings.Body.String())
	s.wait(2, 2)
	delta := s.request("GET", deltaURL, s.token, "", "0", 200)
	require.Equal(t, `"2"`, delta.Header().Get("ETag"))
	var result struct {
		Version    int
		Generation int64
		Latest     bool
		Changed    []search.Change
	}
	require.NoError(t, json.Unmarshal(delta.Body.Bytes(), &result))
	require.Equal(t, 2, result.Version)
	require.EqualValues(t, 2, result.Generation)
	require.True(t, result.Latest)
	require.Len(t, result.Changed, 2)
	require.ElementsMatch(t, []string{firstPage, secondPage}, []string{result.Changed[0].PageID, result.Changed[1].PageID})
	for i, change := range result.Changed {
		require.Equal(t, notebookID, change.EntryID)
		require.EqualValues(t, i+1, change.Generation)
	}
	page := s.request("GET", pageURL, s.token, "", "", 200)
	require.Contains(t, page.Body.String(), `"content":"echo echo-end!"`)
	require.Contains(t, page.Body.String(), `"2:1150;1"`)
	require.Empty(t, s.request("GET", pageURL, s.token, "", page.Header().Get("ETag"), 304).Body.String())
	for _, tag := range []string{"2", `"2"`, `W/"2"`, `"1", "2"`, "*"} {
		require.Empty(t, s.request("GET", deltaURL, s.token, "", tag, 304).Body.String())
	}
	s.request("POST", "/search/v1/error", s.token, `{"detail":"private ink"}`, "", 204)
	bob := s.refresh("bob", true)
	s.request("GET", pageURL, bob, "", "", 404)
	require.JSONEq(t, `{"version":2,"generation":0,"latest":true,"changed":[]}`, s.request("GET", deltaURL, bob, "", "", 200).Body.String())
	require.EqualValues(t, 2, s.calls.Load())

	s.app.search.Stop()
	s.app = NewApp(s.cfg)
	s.wait(2, 2)
	s.sync(testdata.Notebook(1152), testdata.Notebook(1151))
	s.wait(3, 2)
	require.EqualValues(t, 3, s.calls.Load())
	delta = s.request("GET", deltaURL, s.token, "", `"2"`, 200)
	require.JSONEq(t, fmt.Sprintf(`{"version":2,"generation":3,"latest":true,"changed":[{"entryId":%q,"pageId":%q,"generation":3}]}`, notebookID, firstPage), delta.Body.String())
	require.Contains(t, s.request("GET", pageURL, s.token, "", "", 200).Body.String(), `"2:1152;1"`)

	// An empty v6 page clears the old record without an HWR request.
	s.sync([]byte("reMarkable .lines file, version=6          "), nil)
	s.wait(4, 1)
	empty := s.request("GET", pageURL, s.token, "", "", 200).Body.String()
	require.Contains(t, empty, `"content":""`)
	require.Contains(t, empty, `"strokes":[]`)
	s.sync(nil, nil)
	s.wait(4, 0)
	s.request("GET", pageURL, s.token, "", "", 404)
	require.EqualValues(t, 3, s.calls.Load())
	s.request("PUT", webURL, s.web, `{"enabled":false}`, "", 200)
	s.request("GET", deltaURL, s.token, "", "", 403)
	s.request("GET", pageURL, s.token, "", "", 403)
	s.refresh("alice", false)
}

func TestSearchLanguage(t *testing.T) {
	s := newSearchTest(t, nil)
	s.app.search.Stop()
	s.cfg.HWRLangOverride = "fr_FR"
	s.app = NewApp(s.cfg)
	for _, body := range []string{`{}`, `{"lang":"german"}`, `{"lang":"DE_de"}`, `{"lang":"de-DE"}`, `{"lang":"de_DE_x_y"}`} {
		s.request("PUT", webURL, s.web, body, "", 400)
	}
	for _, lang := range []string{"sr_Cyrl_RS", "ar", ""} {
		s.request("PUT", webURL, s.web, fmt.Sprintf(`{"lang":%q}`, lang), "", 200)
	}
	s.sync(testdata.Notebook(1150), testdata.Notebook(1151))
	s.enable()
	s.wait(2, 2)
	require.Equal(t, "fr_FR", s.lang.Load())

	saved := s.request("PUT", webURL, s.web, `{"lang":"de_DE"}`, "", 200).Body.String()
	require.JSONEq(t, fmt.Sprintf(`{"enabled":true,"available":true,"host":%q,"lang":"de_DE","defaultLang":"fr_FR"}`, strings.TrimPrefix(s.cfg.HWRHost, "http://")), saved)
	require.JSONEq(t, saved, s.request("GET", webURL, s.web, "", "", 200).Body.String())
	s.wait(4, 2)
	require.EqualValues(t, 4, s.calls.Load())
	require.Equal(t, "de_DE", s.lang.Load())

	s.request("PUT", webURL, s.web, `{"lang":""}`, "", 200)
	s.wait(6, 2)
	require.EqualValues(t, 6, s.calls.Load())
	require.Equal(t, "fr_FR", s.lang.Load())
}

func TestSearchReconcileInFlight(t *testing.T) {
	page := testdata.Notebook(1150)
	for name, tc := range map[string]struct {
		reconcile func(s *searchTest)
		calls     int32
		ink, lang string
	}{
		"same root": {func(s *searchTest) {
			// The page in flight owns this marker: it must not be taken for a crash.
			hash, _, err := models.Hash(bytes.NewReader(page))
			require.NoError(s.t, err)
			marker := filepath.Join(s.store.SearchDir("alice"), "parsing")
			require.NoError(s.t, os.WriteFile(marker, []byte(notebookID+"/"+firstPage+" "+hash), 0600))
			s.request("PUT", webURL, s.web, `{"enabled":true}`, "", 200)
			s.settle()
			require.FileExists(s.t, marker)
		}, 1, `"2:1150;1"`, "en_US"},
		"new root": {func(s *searchTest) {
			s.syncAs("alice", s.token, s.notebook("alice", notebookID, content, page, nil), s.notebook("alice", otherID, content, nil, nil))
			s.wait(0, 0)
		}, 1, `"2:1150;1"`, "en_US"},
		"changed page": {func(s *searchTest) {
			s.sync(testdata.Notebook(1151), nil)
			s.wait(0, 0)
		}, 2, `"2:1151;1"`, "en_US"},
		"changed language": {func(s *searchTest) {
			s.request("PUT", webURL, s.web, `{"lang":"de_DE"}`, "", 200)
			s.settle()
		}, 2, `"2:1150;1"`, "de_DE"},
	} {
		t.Run(name, func(t *testing.T) {
			s, release := newBlockedSearch(t)
			tc.reconcile(s)
			require.EqualValues(t, 1, s.calls.Load())
			release()
			s.wait(1, 1)
			require.Contains(t, s.request("GET", pageURL, s.token, "", "", 200).Body.String(), tc.ink)
			require.Equal(t, tc.lang, s.lang.Load())
			// One page is in flight at a time: bob's request follows any duplicate of alice's.
			s.syncAs("bob", s.refresh("bob", true), s.notebook("bob", notebookID, content, page, nil))
			s.waitFor("bob", 1, 1)
			require.EqualValues(t, tc.calls+1, s.calls.Load())
		})
	}
}

func TestSearchStopInFlight(t *testing.T) {
	s, release := newBlockedSearch(t)
	stopped := make(chan struct{})
	go func() {
		s.app.search.Stop()
		close(stopped)
	}()
	s.await(stopped)
	release()
	generation, changed, err := s.app.search.Delta("alice", 0)
	require.NoError(t, err)
	require.Zero(t, generation)
	require.Empty(t, changed)
	require.NoFileExists(t, filepath.Join(s.store.SearchDir("alice"), "parsing"))
	require.EqualValues(t, 1, s.calls.Load())
}

func TestSearchPrerequisites(t *testing.T) {
	s := newSearchTest(t, nil)
	user, err := s.store.GetUser("alice")
	require.NoError(t, err)
	user.Sync15 = false
	require.NoError(t, s.store.UpdateUser(user))
	s.request("PUT", webURL, s.web, `{"enabled":true}`, "", 400)
	s.refresh("alice", false)

	s.app.search.Stop()
	s.cfg.HWRHmac = ""
	user.Sync15 = true
	require.NoError(t, s.store.UpdateUser(user))
	s.app = NewApp(s.cfg)
	s.request("PUT", webURL, s.web, `{"enabled":true}`, "", 400)
	s.refresh("bob", false) // opted in, but recognition is not configured
	require.Zero(t, s.calls.Load())
}

func TestSearchIncompleteRoot(t *testing.T) {
	s := newSearchTest(t, nil)
	s.enable()
	s.sync(testdata.Notebook(1150), nil)
	s.wait(1, 1)
	blobs := s.store.BlobStorage("alice")
	oldRoot, _, err := blobs.GetRootIndex()
	require.NoError(t, err)
	// Hide old text when the replacement is unreadable, but keep the record
	// available for reuse if the original page is restored.
	s.sync([]byte("incomplete v6 data"), nil)
	s.wait(1, 0)
	s.request("GET", pageURL, s.token, "", "", 404)
	s.publish(oldRoot)
	s.wait(1, 1)
	require.EqualValues(t, 1, s.calls.Load())
	// An unreadable document index hides the notebook without blocking the index.
	incomplete := strings.Repeat("a", 64)
	missing := strings.Repeat("b", 64)
	require.NoError(t, blobs.Write(incomplete, strings.NewReader("3\n"+missing+":80000000:"+notebookID+":3:100\n")))
	s.publish(incomplete)
	tree, err := s.store.GetCachedTree("alice")
	require.NoError(t, err)
	require.True(t, tree.Docs[0].Incomplete)
	s.wait(1, 0)
	s.request("GET", pageURL, s.token, "", "", 404)
	s.request("GET", deltaURL, s.token, "", "", 200)
	s.app.search.Stop()
	s.publish(oldRoot)
	s.app = NewApp(s.cfg)
	s.wait(1, 1)
	s.request("GET", pageURL, s.token, "", "", 200)
	require.EqualValues(t, 1, s.calls.Load())
}

func TestSearchFailedPage(t *testing.T) {
	for name, tc := range map[string]struct {
		status int
		body   string
	}{
		"unusable words": {http.StatusOK, `{"label":"lost","words":[]}`},
		"rejected ink":   {http.StatusBadRequest, "rejected"},
	} {
		t.Run(name, func(t *testing.T) {
			s := newSearchTest(t, func(call int32, _ string) (int, string) {
				if call == 1 {
					return tc.status, tc.body
				}
				return 0, ""
			})
			s.enable()
			pages := [][]byte{testdata.Notebook(1150), testdata.Notebook(1151)}
			s.sync(pages[0], pages[1])
			// The other page is recognized in the same pass.
			s.wait(1, 1)
			_, changed, err := s.app.search.Delta("alice", 0)
			require.NoError(t, err)
			failed := 0
			if changed[0].PageID == firstPage {
				failed = 1
			}
			failedURL := "/search/v1/" + notebookID + "/" + []string{firstPage, secondPage}[failed]
			// Neither an unrelated sync nor a restart sends the same ink again.
			s.syncAs("alice", s.token,
				s.notebook("alice", notebookID, content, pages[0], pages[1]),
				s.notebook("alice", otherID, content, pages[0], nil))
			s.wait(2, 2)
			require.EqualValues(t, 3, s.calls.Load())
			s.request("GET", failedURL, s.token, "", "", 404)
			s.app.search.Stop()
			s.app = NewApp(s.cfg)
			pages[failed] = testdata.Notebook(1152)
			s.sync(pages[0], pages[1])
			s.wait(3, 2)
			require.EqualValues(t, 4, s.calls.Load())
			s.request("GET", failedURL, s.token, "", "", 200)
		})
	}
}

// No recover survives the parser exhausting memory; the marker names the page.
func TestSearchInterruptedParse(t *testing.T) {
	s := newSearchTest(t, nil)
	s.enable()
	s.app.search.Stop()
	page := testdata.Notebook(1150)
	hash, _, err := models.Hash(bytes.NewReader(page))
	require.NoError(t, err)
	marker := filepath.Join(s.store.SearchDir("alice"), "parsing")
	require.NoError(t, os.MkdirAll(filepath.Dir(marker), 0700))
	require.NoError(t, os.WriteFile(marker, []byte(notebookID+"/"+firstPage+" "+hash), 0600))
	s.app = NewApp(s.cfg)
	s.sync(page, testdata.Notebook(1151))
	s.wait(1, 1)
	s.request("GET", pageURL, s.token, "", "", 404)
	require.EqualValues(t, 1, s.calls.Load())
	require.NoFileExists(t, marker)
}

func TestSearchProviderError(t *testing.T) {
	for name, tc := range map[string]struct {
		status int
		body   string
	}{
		"outage":     {http.StatusInternalServerError, "unavailable"},
		"quota":      {http.StatusTooManyRequests, "slow down"},
		"proxy page": {http.StatusOK, "<html>Bad gateway</html>"},
	} {
		t.Run(name, func(t *testing.T) {
			failed := make(chan struct{})
			s := newSearchTest(t, func(call int32, _ string) (int, string) {
				if call == 1 {
					close(failed)
					return tc.status, tc.body
				}
				return 0, ""
			})
			pages := s.notebook("alice", notebookID, content, testdata.Notebook(1150), testdata.Notebook(1151))
			s.syncAs("alice", s.token, pages)
			s.restartEnabled()
			s.await(failed)
			// The failed pass made one request and held nobody else up.
			bob := s.refresh("bob", true)
			s.syncAs("bob", bob, s.notebook("bob", notebookID, content, testdata.Notebook(1150), nil))
			s.waitFor("bob", 1, 1)
			require.EqualValues(t, 2, s.calls.Load())
			// Nothing was held against the unchanged pages: the next sync sends both.
			s.syncAs("alice", s.token, pages, s.notebook("alice", otherID, content, nil, nil))
			s.wait(2, 2)
			require.EqualValues(t, 4, s.calls.Load())
		})
	}
}

func TestSearchUnreadableContent(t *testing.T) {
	otherURL := "/search/v1/" + otherID + "/" + firstPage
	for name, unreadable := range map[string]string{
		"page list": `{"fileType":"notebook","cPages":[]}`,
		"json":      `{not json`,
	} {
		t.Run(name, func(t *testing.T) {
			s := newSearchTest(t, nil)
			s.enable()
			healthy := s.notebook("alice", notebookID, content, testdata.Notebook(1150), nil)
			for _, step := range []struct {
				content    string
				generation int64
				pages      int
				status     int
			}{{unreadable, 1, 1, 404}, {content, 2, 2, 200}, {unreadable, 2, 1, 404}, {content, 2, 2, 200}} {
				s.syncAs("alice", s.token, healthy, s.notebook("alice", otherID, step.content, testdata.Notebook(1151), nil))
				s.wait(step.generation, step.pages)
				s.request("GET", deltaURL, s.token, "", "", 200)
				s.request("GET", pageURL, s.token, "", "", 200)
				s.request("GET", otherURL, s.token, "", "", step.status)
			}
			require.EqualValues(t, 2, s.calls.Load())
		})
	}
}

func TestSearchMissingPageBlob(t *testing.T) {
	s := newSearchTest(t, nil)
	first, second := testdata.Notebook(1150), testdata.Notebook(1151)
	doc := s.notebook("alice", notebookID, content, first, second)
	hash, _, err := models.Hash(bytes.NewReader(first))
	require.NoError(t, err)
	require.NoError(t, os.Remove(filepath.Join(filepath.Dir(s.store.SearchDir("alice")), fs.SyncFolder, hash)))
	s.syncAs("alice", s.token, doc)
	s.restartEnabled()
	s.wait(1, 1)
	s.request("GET", pageURL, s.token, "", "", 404)
	require.EqualValues(t, 1, s.calls.Load())
	// The missing blob was not held against the page: it is read once it arrives.
	require.NoError(t, s.store.BlobStorage("alice").Write(hash, bytes.NewReader(first)))
	s.syncAs("alice", s.token, doc, s.notebook("alice", otherID, content, nil, nil))
	s.wait(2, 2)
	s.request("GET", pageURL, s.token, "", "", 200)
	require.EqualValues(t, 2, s.calls.Load())
}

func TestSearchFairness(t *testing.T) {
	started := make(chan struct{}, 2)
	resume := make(chan struct{})
	s := newSearchTest(t, func(_ int32, lang string) (int, string) {
		if lang == "en_US" {
			started <- struct{}{}
			<-resume
		}
		return 0, ""
	})
	release := sync.OnceFunc(func() { close(resume) })
	defer release()
	bob := s.german("bob")
	s.sync(testdata.Notebook(1150), testdata.Notebook(1151))
	s.restartEnabled()
	s.await(started)
	// bob's root advances while alice's first request is still held.
	s.syncAs("bob", bob, s.notebook("bob", notebookID, content, testdata.Notebook(1150), nil))
	s.waitFor("bob", 0, 0)
	s.request("GET", deltaURL, bob, "", "", 200)
	require.Equal(t, []string{"en_US"}, s.order())
	resume <- struct{}{}
	// His page goes before her second one, which stays held.
	s.await(started)
	require.Equal(t, []string{"en_US", "de_DE", "en_US"}, s.order())
	s.waitFor("bob", 1, 1)
	s.request("GET", pageURL, bob, "", "", 200)
	_, changed, err := s.app.search.Delta("alice", 0)
	require.NoError(t, err)
	require.Len(t, changed, 1)
	release()
	s.wait(2, 2)
	require.EqualValues(t, 3, s.calls.Load())
}

func TestSearchRoundRobin(t *testing.T) {
	started := make(chan struct{})
	resume := make(chan struct{})
	s := newSearchTest(t, func(call int32, _ string) (int, string) {
		if call == 1 {
			close(started)
			<-resume
		}
		return 0, ""
	})
	release := sync.OnceFunc(func() { close(resume) })
	defer release()
	notebooks := func(uid string) []*models.HashDoc {
		return []*models.HashDoc{
			s.notebook(uid, notebookID, content, testdata.Notebook(1150), testdata.Notebook(1151)),
			s.notebook(uid, otherID, content, testdata.Notebook(1152), testdata.Notebook(1153)),
		}
	}
	bob := s.german("bob")
	s.syncAs("alice", s.token, notebooks("alice")...)
	s.restartEnabled()
	s.await(started)
	// Both backlogs are queued before the first page lands.
	s.syncAs("bob", bob, notebooks("bob")...)
	s.waitFor("bob", 0, 0)
	release()
	s.wait(4, 4)
	s.waitFor("bob", 4, 4)
	require.Equal(t, []string{"en_US", "de_DE", "en_US", "de_DE", "en_US", "de_DE", "en_US", "de_DE"}, s.order())
}

func TestSearchLanguageRecords(t *testing.T) {
	started := make(chan struct{}, 2)
	resume := make(chan struct{})
	s := newSearchTest(t, func(_ int32, lang string) (int, string) {
		if lang == "de_DE" {
			started <- struct{}{}
			<-resume
		}
		return 0, ""
	})
	defer close(resume)
	s.enable()
	s.sync(testdata.Notebook(1150), nil)
	s.wait(1, 1)
	// Records from before the language setting were recognized with the default.
	s.app.search.Stop()
	name := filepath.Join(s.store.SearchDir("alice"), "index.json")
	manifest, err := os.ReadFile(name)
	require.NoError(t, err)
	require.Contains(t, string(manifest), `,"lang":"en_US"`)
	require.NoError(t, os.WriteFile(name, bytes.Replace(manifest, []byte(`,"lang":"en_US"`), nil, 1), 0600))
	s.app = NewApp(s.cfg)
	s.sync(testdata.Notebook(1150), testdata.Notebook(1151))
	s.wait(2, 2)
	require.EqualValues(t, 2, s.calls.Load())
	// A language change hides the old text before the first page is redone.
	s.request("PUT", webURL, s.web, `{"lang":"de_DE"}`, "", 200)
	s.await(started)
	s.request("GET", pageURL, s.token, "", "", 404)
	require.JSONEq(t, `{"version":2,"generation":2,"latest":true,"changed":[]}`, s.request("GET", deltaURL, s.token, "", "", 200).Body.String())
}
