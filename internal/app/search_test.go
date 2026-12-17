package app

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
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
	pageURL    = "/search/v1/" + notebookID + "/" + firstPage
	deltaURL   = "/search/v1/delta"
	webURL     = "/ui/api/handwriting-search"
)

type searchTest struct {
	t     *testing.T
	app   App
	cfg   *config.Config
	store *fs.FileSystemStorage
	web   string
	token string
	calls atomic.Int32
}

func newSearchTest(t *testing.T, onCall func(int32)) *searchTest {
	s := &searchTest{t: t}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := s.calls.Add(1)
		if onCall != nil {
			onCall(n)
		}
		io.WriteString(w, testdata.JIIX)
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

// Publish synthetic notebook blobs through the same v3 root endpoint used by
// the tablet. These are real hash indexes, not mocked results of GetCachedTree.
func (s *searchTest) sync(first, second []byte) {
	s.t.Helper()
	blobs := s.store.BlobStorage("alice")
	doc := models.NewHashDoc("", notebookID, common.DocumentType)
	add := func(name string, data []byte) {
		hash, size, err := models.Hash(bytes.NewReader(data))
		require.NoError(s.t, err)
		require.NoError(s.t, blobs.Write(hash, bytes.NewReader(data)))
		require.NoError(s.t, doc.AddFile(models.NewHashEntry(hash, name, size)))
	}
	add(notebookID+".metadata", []byte(`{"type":"DocumentType"}`))
	add(notebookID+".content", []byte(fmt.Sprintf(`{"fileType":"notebook","cPages":{"pages":[{"id":%q},{"id":%q}]}}`, firstPage, secondPage)))
	if first != nil {
		add(notebookID+"/"+firstPage+".rm", first)
	}
	if second != nil {
		add(notebookID+"/"+secondPage+".rm", second)
	}
	index, err := doc.IndexReader()
	require.NoError(s.t, err)
	defer index.Close()
	require.NoError(s.t, blobs.Write(doc.Hash, index))
	tree := &models.HashTree{SchemaVersion: "3"}
	require.NoError(s.t, tree.Add(doc))
	root, err := tree.RootIndex()
	require.NoError(s.t, err)
	defer root.Close()
	require.NoError(s.t, blobs.Write(tree.Hash, root))
	s.publish(tree.Hash)
}

func (s *searchTest) publish(hash string) {
	s.t.Helper()
	_, gen, err := s.store.BlobStorage("alice").GetRootIndex()
	require.NoError(s.t, err)
	s.request("PUT", "/sync/v3/root", s.token, fmt.Sprintf(`{"hash":%q,"generation":%d}`, hash, gen), "", 200)
}

func (s *searchTest) wait(generation int64, pages int) {
	s.t.Helper()
	require.Eventually(s.t, func() bool {
		gen, changes, err := s.app.search.Delta("alice", 0)
		return err == nil && gen == generation && len(changes) == pages
	}, 5*time.Second, 10*time.Millisecond)
}

func TestHandwritingSearch(t *testing.T) {
	s := newSearchTest(t, nil)
	s.request("GET", webURL, "", "", "", 401)
	s.request("GET", deltaURL, "", "", "", 401)
	s.request("GET", pageURL, s.token, "", "", 403)
	settings := s.request("GET", "/search/v1/settings", s.token, "", "", 200)
	require.JSONEq(t, `{"searchEnabled":false}`, settings.Body.String())
	web := s.request("GET", webURL, s.web, "", "", 200)
	require.JSONEq(t, fmt.Sprintf(`{"enabled":false,"available":true,"host":%q}`, strings.TrimPrefix(s.cfg.HWRHost, "http://")), web.Body.String())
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

func TestSearchDiscardsSupersededResult(t *testing.T) {
	started := make(chan struct{})
	resume := make(chan struct{})
	s := newSearchTest(t, func(call int32) {
		if call == 1 {
			close(started)
			<-resume
		}
	})
	release := sync.OnceFunc(func() { close(resume) })
	defer release()
	s.enable()
	s.sync(testdata.Notebook(1150), nil)
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("recognition did not start")
	}
	s.sync(testdata.Notebook(1151), nil)
	release()
	s.wait(1, 1)
	require.Contains(t, s.request("GET", pageURL, s.token, "", "", 200).Body.String(), `"2:1151;1"`)
	require.EqualValues(t, 2, s.calls.Load())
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
	// A referenced document index is not readable yet. Never publish the
	// partially mirrored tree as an empty library, even on restart.
	incomplete := strings.Repeat("a", 64)
	missing := strings.Repeat("b", 64)
	require.NoError(t, blobs.Write(incomplete, strings.NewReader("3\n"+missing+":80000000:"+notebookID+":3:100\n")))
	s.publish(incomplete)
	_, err = s.store.GetCachedTree("alice")
	require.Error(t, err)
	s.request("GET", pageURL, s.token, "", "", 503)
	s.app.search.Stop()
	s.publish(oldRoot)
	s.app = NewApp(s.cfg)
	s.wait(1, 1)
	s.request("GET", pageURL, s.token, "", "", 200)
	require.EqualValues(t, 1, s.calls.Load())
}
