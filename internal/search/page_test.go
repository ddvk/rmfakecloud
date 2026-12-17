package search

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/ddvk/rmfakecloud/internal/config"
	"github.com/ddvk/rmfakecloud/internal/hwr"
	"github.com/ddvk/rmfakecloud/internal/search/testdata"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNotebookPage(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/api/v4.0/iink/batch", r.URL.Path)
		assert.Equal(t, hwr.JIIX, r.Header.Get("Accept"))
		body, err := io.ReadAll(r.Body)
		assert.NoError(t, err)
		assert.JSONEq(t, `{
		 "contentType":"Text","xDPI":226,"yDPI":226,
		 "configuration":{"lang":"de_DE","export":{"jiix":{"strokes":true,"text":{"words":true,"chars":true}}}},
		 "strokeGroups":[{"strokes":[
		  {"x":[113,113],"y":[113,226]}, {"x":[226,226],"y":[113,226]},
		  {"x":[339,339],"y":[113,226]}, {"x":[452,452],"y":[113,226]},
		  {"x":[565,565],"y":[113,226]}
		 ]}]}`, string(body))
		io.WriteString(w, testdata.JIIX)
	}))
	defer server.Close()
	client := &hwr.HWRClient{Cfg: &config.Config{
		HWRApplicationKey: "test", HWRHmac: "test", HWRHost: server.URL, HWRLangOverride: "de_DE",
	}}
	page, ink, err := readInk(bytes.NewReader(testdata.Notebook(1150)))
	require.NoError(t, err)
	require.NoError(t, recognize(t.Context(), client, page, ink))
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
	require.NoError(t, recognize(t.Context(), client, page, ink))
	require.Equal(t, [][]string{{"1:1123;1"}, {"1:1124;1"}}, page.Handwritten.MainStrokes.Strokes)
}
