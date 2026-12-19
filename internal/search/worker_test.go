package search

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/ddvk/rmfakecloud/internal/config"
	"github.com/ddvk/rmfakecloud/internal/hwr"
	"github.com/ddvk/rmfakecloud/internal/search/testdata"
	"github.com/ddvk/rmfakecloud/internal/storage/models"
	"github.com/stretchr/testify/require"
)

func TestMalformedInk(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, testdata.JIIX)
	}))
	defer server.Close()
	idx := &Index{ctx: t.Context(), client: &hwr.HWRClient{Cfg: &config.Config{
		HWRApplicationKey: "test", HWRHmac: "test", HWRHost: server.URL,
	}}}
	ink := testdata.Notebook(1150)
	marker := filepath.Join(t.TempDir(), parsingFile)
	_, err := idx.text("en_US", marker, ink)
	require.NoError(t, err)
	// Must return, with or without an error.
	for n := range ink {
		idx.text("en_US", marker, ink[:n])
	}
	// Not the declared lengths: rmscene allocates those before reading.
	for _, at := range []int{0, 47, 50, 51, 60, 108, 111, 150, 656} {
		for _, value := range []byte{0x00, 0x7f, 0xff} {
			data := bytes.Clone(ink)
			data[at] = value
			idx.text("en_US", marker, data)
		}
	}
}

func TestRecoveredPanic(t *testing.T) {
	err := func() (err error) {
		defer recovered(&err)
		var missing map[string]string
		missing["page"] = "ink"
		return nil
	}()
	require.ErrorIs(t, err, errPanic)
	require.NotErrorIs(t, err, errProvider)
	require.NoError(t, func() (err error) {
		defer recovered(&err)
		return nil
	}())
}

type panicking struct{ models.RemoteStorage }

func (panicking) GetRootIndex() (string, int64, error) { panic("storage") }

func TestWorkerRecovers(t *testing.T) {
	idx := &Index{ctx: t.Context()}
	results := make(chan work, 1)
	flying, err := idx.start(&job{blobs: panicking{}, todo: []string{"page"}}, results)
	require.ErrorIs(t, err, errPanic)
	require.Nil(t, flying)
	_, err = idx.commit(&job{blobs: panicking{}}, work{})
	require.ErrorIs(t, err, errPanic)
	// The owner waits for a result: a helper that panics must still send one.
	idx.fetch(work{key: "page"}, panicking{}, t.TempDir(), results)
	require.ErrorIs(t, (<-results).err, errAborted)
	// A nil client panics inside recognition, after the ink was read.
	_, err = idx.text("en_US", filepath.Join(t.TempDir(), parsingFile), testdata.Notebook(1150))
	require.ErrorIs(t, err, errPanic)
	require.NotErrorIs(t, err, errInk)
	_, err = idx.text("en_US", filepath.Join(t.TempDir(), parsingFile), []byte("not ink"))
	require.ErrorIs(t, err, errInk)
}
