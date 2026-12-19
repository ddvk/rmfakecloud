package search

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/ddvk/rmfakecloud/internal/config"
	"github.com/ddvk/rmfakecloud/internal/hwr"
	"github.com/ddvk/rmfakecloud/internal/model"
	"github.com/ddvk/rmfakecloud/internal/search/testdata"
	"github.com/ddvk/rmfakecloud/internal/storage/fs"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNotebookPage(t *testing.T) {
	requests := make(chan []byte, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/api/v4.0/iink/batch", r.URL.Path)
		assert.Equal(t, hwr.JIIX, r.Header.Get("Accept"))
		body, err := io.ReadAll(r.Body)
		assert.NoError(t, err)
		requests <- body
		io.WriteString(w, testdata.JIIX)
	}))
	defer server.Close()
	cfg := &config.Config{
		DataDir: t.TempDir(), HWRApplicationKey: "test", HWRHmac: "test", HWRHost: server.URL,
	}
	store := fs.NewStorage(cfg)
	require.NoError(t, store.RegisterUser(&model.User{ID: "default"}))
	require.NoError(t, store.RegisterUser(&model.User{ID: "german", HandwritingSearchLang: "de_DE"}))
	idx := &Index{fs: store, client: &hwr.HWRClient{Cfg: cfg}}
	for _, tc := range []struct{ uid, override, lang string }{
		{"default", "", "en_US"},
		{"default", "fr_FR", "fr_FR"},
		{"german", "fr_FR", "de_DE"},
	} {
		cfg.HWRLangOverride = tc.override
		lang := idx.lang(tc.uid)
		require.Equal(t, tc.lang, lang)
		page, ink, err := readInk(bytes.NewReader(testdata.Notebook(1150)))
		require.NoError(t, err)
		require.NoError(t, recognize(t.Context(), idx.client, lang, page, ink))
		assert.JSONEq(t, fmt.Sprintf(`{
		 "contentType":"Text","xDPI":226,"yDPI":226,
		 "configuration":{"lang":%q,"export":{"jiix":{"strokes":true,"text":{"words":true,"chars":true}}}},
		 "strokeGroups":[{"strokes":[
		  {"x":[113,113],"y":[113,226]}, {"x":[226,226],"y":[113,226]},
		  {"x":[339,339],"y":[113,226]}, {"x":[452,452],"y":[113,226]},
		  {"x":[565,565],"y":[113,226]}
		 ]}]}`, tc.lang), string(<-requests))
		body, err := json.Marshal(page)
		require.NoError(t, err)
		assert.JSONEq(t, `{
		 "type":"DocumentType",
		 "authorMap":{"1":"44332211-6655-8877-99aa-bbccddeeff01","2":"44332211-6655-8877-99aa-bbccddeeff02"},
		 "handwritten":{"content":"echo echo-end!","mainStrokes":{
		  "resolution":"word","strokes":[["1:1123;2"],["1:1130;1"],["1:1140;1","2:1150;1"]]
		 }}
		}`, string(body))
	}
	require.Equal(t, "en_US", (&Index{client: &hwr.HWRClient{}}).DefaultLang())
}

func TestRecognitionFailures(t *testing.T) {
	type response struct {
		status int
		body   string
	}
	responses := make(chan response, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		res := <-responses
		w.WriteHeader(res.status)
		io.WriteString(w, res.body)
	}))
	defer server.Close()
	client := &hwr.HWRClient{Cfg: &config.Config{
		HWRApplicationKey: "test", HWRHmac: "test", HWRHost: server.URL,
	}}
	page, ink, err := readInk(bytes.NewReader(testdata.Notebook(1150)))
	require.NoError(t, err)
	for _, tc := range []struct {
		response
		provider bool
	}{
		{response{400, "rejected"}, false},
		{response{413, "rejected"}, false},
		{response{422, "rejected"}, false},
		{response{401, "denied"}, true},
		{response{403, "denied"}, true},
		{response{408, "slow"}, true},
		{response{429, "quota"}, true},
		{response{500, "down"}, true},
		{response{503, "down"}, true},
		{response{200, "<html>Bad gateway</html>"}, true},
		{response{200, `{"message":"rate limited"}`}, true},
		{response{200, `{"type":"Text","label":""}`}, false},
		{response{200, `{"label":"lost"}`}, false},
		{response{200, `{"label":"lost","words":[{"label":"lost"}]}`}, false},
	} {
		responses <- tc.response
		err := recognize(t.Context(), client, "en_US", page, ink)
		require.Error(t, err)
		require.Equal(t, tc.provider, errors.Is(err, errProvider), "%d %s", tc.status, tc.body)
		if tc.status != http.StatusOK {
			var status hwr.StatusError
			require.ErrorAs(t, err, &status)
			require.Equal(t, tc.status, status.Code)
		}
	}
	// Manual conversion reports the status the way it always did.
	responses <- response{413, "rejected"}
	_, err = client.SendRequest([]byte(`{}`))
	require.EqualError(t, err, "not ok, Status: 413")
	require.ErrorAs(t, err, new(hwr.StatusError))
	server.Close()
	require.ErrorIs(t, recognize(t.Context(), client, "en_US", page, ink), errProvider)
}

func TestRejectUncertainMapping(t *testing.T) {
	_, ink, err := readInk(bytes.NewReader(testdata.Notebook(1150)))
	require.NoError(t, err)
	item := stroke{X: []float64{12.7, 12.7}, Y: []float64{12.7, 25.4}}
	parts := []word{{Label: "a", Items: []stroke{item}}}
	_, err = mapWords("a b", parts, ink)
	require.ErrorIs(t, err, errMapping)
	_, err = mapWords("a", parts, append(ink, ink[0]))
	require.ErrorIs(t, err, errMapping)
	item.Y[1] = 25.5
	_, err = mapWords("a", parts, ink)
	require.ErrorIs(t, err, errMapping)
}

func TestHyphenatedJIIXWord(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"label":"A-字","words":[{"label":"A-字"}],"chars":[
		  {"label":"A","items":[{"X":[12.7,12.7],"Y":[12.7,25.4]}]},
		  {"label":"-"},
		  {"label":"字","items":[{"X":[25.4,25.4],"Y":[12.7,25.4]}]}
		]}`)
	}))
	defer server.Close()
	client := &hwr.HWRClient{Cfg: &config.Config{
		HWRApplicationKey: "test", HWRHmac: "test", HWRHost: server.URL,
	}}
	page, ink, err := readInk(bytes.NewReader(testdata.Notebook(1150)))
	require.NoError(t, err)
	require.NoError(t, recognize(t.Context(), client, "en_US", page, ink))
	require.Equal(t, [][]string{{"1:1123;1"}, {"1:1124;1"}}, page.Handwritten.MainStrokes.Strokes)
}
