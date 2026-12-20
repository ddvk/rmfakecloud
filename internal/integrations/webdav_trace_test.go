package integrations

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ddvk/rmfakecloud/internal/model"
	"github.com/sirupsen/logrus"
	"github.com/sirupsen/logrus/hooks/test"
)

const emptyMultistatus = `<?xml version="1.0" encoding="utf-8"?>
<d:multistatus xmlns:d="DAV:">
 <d:response>
  <d:href>/dav/</d:href>
  <d:propstat>
   <d:prop><d:resourcetype><d:collection/></d:resourcetype></d:prop>
   <d:status>HTTP/1.1 200 OK</d:status>
  </d:propstat>
 </d:response>
</d:multistatus>`

func TestWebDavTraceLoggingWithoutInsecureAndWithoutPassword(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusMultiStatus)
		w.Write([]byte(emptyMultistatus))
	}))
	defer srv.Close()

	hook := test.NewGlobal()
	defer hook.Reset()
	oldLevel := logrus.GetLevel()
	logrus.SetLevel(logrus.TraceLevel)
	defer logrus.SetLevel(oldLevel)

	const secret = "s3cret-webdav-password"
	w := newWebDav(model.IntegrationConfig{
		Address:  srv.URL + "/dav/",
		Username: "user",
		Password: secret,
		Insecure: false,
	})

	if _, err := w.List("root", 1); err != nil {
		t.Fatal(err)
	}

	sawPropfind := false
	for _, e := range hook.AllEntries() {
		if strings.Contains(e.Message, secret) {
			t.Errorf("password written to log: %q", e.Message)
		}
		if strings.Contains(e.Message, "PROPFIND") && strings.Contains(e.Message, "depth: 1") {
			sawPropfind = true
		}
	}
	if !sawPropfind {
		t.Error("expected a trace entry for the PROPFIND request with its Depth header")
	}
}
