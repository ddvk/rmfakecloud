package integrations

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ddvk/rmfakecloud/internal/model"
)

// OpenCloud answers the OPTIONS request of Connect with 204 instead of 200.
func TestWebDavUploadWhenConnectReturnsNoContent(t *testing.T) {
	const content = "hello webdav"

	var gotPath, gotBody string
	var gotLength int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if user, pass, ok := r.BasicAuth(); !ok || user != "user" || pass != "password" {
			w.Header().Set("WWW-Authenticate", `Basic realm="test"`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.Method {
		case http.MethodOptions:
			w.WriteHeader(http.StatusNoContent)
		case "MKCOL":
			w.WriteHeader(http.StatusMethodNotAllowed)
		case http.MethodPut:
			body, err := io.ReadAll(r.Body)
			if err != nil {
				t.Error(err)
			}
			gotPath, gotBody, gotLength = r.URL.Path, string(body), r.ContentLength
			w.WriteHeader(http.StatusCreated)
		default:
			t.Errorf("unexpected %s request", r.Method)
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	defer srv.Close()

	w := newWebDav(model.IntegrationConfig{
		Address:  srv.URL + "/remote.php/webdav/",
		Username: "user",
		Password: "password",
	})

	// The tablet's request body is not seekable, so its size is not known up front.
	id, err := w.Upload(rootFolder, "test", "pdf", io.NopCloser(strings.NewReader(content)))
	if err != nil {
		t.Fatal(err)
	}

	if want := encodeName("/test.pdf"); id != want {
		t.Errorf("id = %q, want %q", id, want)
	}
	if want := "/remote.php/webdav/test.pdf"; gotPath != want {
		t.Errorf("path = %q, want %q", gotPath, want)
	}
	if gotBody != content {
		t.Errorf("body = %q, want %q", gotBody, content)
	}
	// Without a Content-Length the upload is chunked, which some servers store as an empty file.
	if gotLength != int64(len(content)) {
		t.Errorf("Content-Length = %d, want %d", gotLength, len(content))
	}
}
